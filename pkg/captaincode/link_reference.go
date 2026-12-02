package captaincode

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

// A reference is something the owner pointed a hub at (a paper, a page, an
// item of a recap) that the hub routed to one linked folder. It is data, not
// a prompt: it carries no passkey assertion, so the brain never runs it as
// the owner's own words. The brain wraps it in a preamble it writes itself
// and either holds it for the owner or queues it for the folder's open TUI,
// depending on the folder's references mode (brain_link_reference.go).

// Reference kinds: relevant to the folder's work, or worth keeping in mind
// without being tied to one project.
const (
	LinkReferenceRelevant = "relevant"
	LinkReferenceWatch    = "watch"
)

const (
	linkReferenceItemLimit      = 20
	linkReferenceSubjectLimit   = 200
	linkReferenceTitleLimit     = 200
	linkReferenceURLLimit       = 2048
	linkReferenceGistLimit      = 1500
	linkReferenceWhyLimit       = 800
	linkReferenceFirstStepLimit = 500
	// linkReferenceJSONLimit bounds the payload's JSON so the signed,
	// base64-encoded envelope always fits linkMaxBody: four thirds of it
	// plus the envelope's own fields stays under 64 KiB.
	linkReferenceJSONLimit = 46 * 1024
)

// LinkReference is the payload of a hub's "reference" stream event.
type LinkReference struct {
	StreamID    string              `json:"stream_id"`
	ReferenceID string              `json:"reference_id"`
	Folder      string              `json:"folder"`
	Kind        string              `json:"kind"`
	Subject     string              `json:"subject"`
	Origin      string              `json:"origin"`
	ReceivedAt  int64               `json:"received_at"`
	Items       []LinkReferenceItem `json:"items"`
}

// LinkReferenceItem is one item of a reference.
type LinkReferenceItem struct {
	Title     string `json:"title"`
	URL       string `json:"url,omitempty"`
	Gist      string `json:"gist"`
	Why       string `json:"why"`
	FirstStep string `json:"first_step,omitempty"`
}

// linkReferenceText reports whether s is valid UTF-8 within max bytes with
// no control character, except a newline where multiline is allowed.
func linkReferenceText(s string, max int, multiline, optional bool) bool {
	if s == "" {
		return optional
	}
	if len(s) > max || !utf8.ValidString(s) || strings.TrimSpace(s) == "" {
		return false
	}
	for _, r := range s {
		if r == '\n' && multiline {
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == ' ' || r == ' ' {
			return false
		}
	}
	return true
}

// linkReferenceURL accepts an absolute http(s) URL with a host and no user
// information.
func linkReferenceURL(raw string) bool {
	if raw == "" {
		return true
	}
	if !linkReferenceText(raw, linkReferenceURLLimit, false, false) || strings.ContainsAny(raw, " \t") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return false
	}
	return true
}

// Valid checks a reference against the protocol's rules.
func (r LinkReference) Valid() error {
	if !linkIdentifier.MatchString(r.StreamID) || !linkIdentifier.MatchString(r.ReferenceID) {
		return fmt.Errorf("invalid reference stream or id")
	}
	if !LinkPresenceLabel(r.Folder) {
		return fmt.Errorf("reference folder is outside the label profile")
	}
	if r.Kind != LinkReferenceRelevant && r.Kind != LinkReferenceWatch {
		return fmt.Errorf("reference kind must be %q or %q", LinkReferenceRelevant, LinkReferenceWatch)
	}
	if !linkReferenceText(r.Subject, linkReferenceSubjectLimit, false, false) {
		return fmt.Errorf("reference subject is outside the bounds")
	}
	if !LinkPresenceLabel(r.Origin) {
		return fmt.Errorf("reference origin is outside the label profile")
	}
	if r.ReceivedAt <= 0 {
		return fmt.Errorf("reference has no receipt time")
	}
	if len(r.Items) == 0 || len(r.Items) > linkReferenceItemLimit {
		return fmt.Errorf("a reference holds 1 to %d items", linkReferenceItemLimit)
	}
	for _, item := range r.Items {
		if !linkReferenceText(item.Title, linkReferenceTitleLimit, false, false) ||
			!linkReferenceText(item.Gist, linkReferenceGistLimit, true, false) ||
			!linkReferenceText(item.Why, linkReferenceWhyLimit, true, false) ||
			!linkReferenceText(item.FirstStep, linkReferenceFirstStepLimit, true, true) {
			return fmt.Errorf("a reference item holds text outside the bounds")
		}
		if !linkReferenceURL(item.URL) {
			return fmt.Errorf("a reference item URL is not an absolute http(s) URL")
		}
	}
	if raw, err := json.Marshal(r); err != nil || len(raw) > linkReferenceJSONLimit {
		return fmt.Errorf("reference is too large for one link message")
	}
	return nil
}

// LinkDecodeReference reads a reference strictly: no unknown field, no
// trailing data, then Valid.
func LinkDecodeReference(raw []byte) (LinkReference, error) {
	var r LinkReference
	if len(raw) > linkMaxBody {
		return r, fmt.Errorf("reference is too large")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return LinkReference{}, err
	}
	if dec.Decode(new(any)) != io.EOF {
		return LinkReference{}, fmt.Errorf("trailing reference JSON")
	}
	return r, r.Valid()
}

// linkStreamPostReferenceReceipt tells the hub whether this machine took a
// reference, and verifies the hub's acknowledgement.
func linkStreamPostReferenceReceipt(ctx context.Context, client *http.Client, opts LinkStreamOptions, pub ed25519.PublicKey, ref LinkReference, acceptErr error) error {
	status := "accepted"
	code := LinkPromptReceiptCode(acceptErr)
	if acceptErr != nil {
		status = "refused"
	}
	payload := struct {
		ReferenceID string `json:"reference_id"`
		Status      string `json:"status"`
		Code        string `json:"code,omitempty"`
	}{ReferenceID: ref.ReferenceID, Status: status, Code: code}
	posted, err := LinkSign(opts.Key, opts.MachineID, linkBrainDirection, "reference.receipt", payload, time.Now())
	if err != nil {
		return linkRefuse("the link signing key is missing: %v", err)
	}
	raw, err := json.Marshal(posted)
	if err != nil || len(raw) > linkMaxBody {
		return linkRefuse("the reference receipt this machine builds is too large")
	}
	reqCtx, cancel := context.WithTimeout(ctx, linkPostLimit)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, linkEndpoint(opts.Hub.URL, "/messages"), bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("the reference receipt request could not be built: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("the reference receipt could not be delivered: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, linkMaxBody+1))
	if err != nil {
		return fmt.Errorf("the hub's reference acknowledgement could not be read: %w", err)
	}
	if len(body) > linkMaxBody {
		return linkRefuse("the hub's reference acknowledgement is too large")
	}
	if resp.StatusCode != http.StatusOK {
		return linkStreamStatus(pub, opts.MachineID, resp.StatusCode, body)
	}
	var reply LinkEnvelope
	if err := LinkDecodeEnvelope(body, &reply); err != nil {
		return linkRefuse("the hub's reference acknowledgement is not a link envelope")
	}
	if err := LinkVerify(pub, reply, linkHubDirection, time.Now()); err != nil {
		return linkRefuse("the hub's reference acknowledgement cannot be verified")
	}
	if reply.MachineID != opts.MachineID || reply.Type != "reference.acknowledged" {
		return linkRefuse("the hub answered a reference receipt with another machine or message type")
	}
	var ack struct {
		ReferenceID string `json:"reference_id"`
		Status      string `json:"status"`
	}
	if err := LinkDecodePayload(reply, &ack); err != nil {
		return linkRefuse("the hub's reference acknowledgement cannot be read")
	}
	if ack.ReferenceID != ref.ReferenceID || ack.Status != status {
		return linkRefuse("the hub acknowledged a different reference receipt")
	}
	return nil
}
