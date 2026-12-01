package captaincode

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	pres "github.com/lemma-ventures/captaincode/internal/presence"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testReference() LinkReference {
	return LinkReference{
		StreamID: "stream-one", ReferenceID: "ref-one", Folder: "oak", Kind: LinkReferenceRelevant,
		Subject: "Daily recap", Origin: "email via relay", ReceivedAt: 1796000000,
		Items: []LinkReferenceItem{{Title: "A faster prover", URL: "https://example.org/paper?id=1", Gist: "It halves proving time.\nSecond line.", Why: "The folder builds a prover.", FirstStep: "Read section 3."}},
	}
}

func TestLinkReferenceValid(t *testing.T) {
	require.NoError(t, testReference().Valid())
	watch := testReference()
	watch.Kind = LinkReferenceWatch
	watch.Items[0].URL = ""
	watch.Items[0].FirstStep = ""
	require.NoError(t, watch.Valid())

	for name, change := range map[string]func(*LinkReference){
		"bad id":           func(r *LinkReference) { r.ReferenceID = "../x" },
		"bad stream":       func(r *LinkReference) { r.StreamID = "" },
		"bad folder":       func(r *LinkReference) { r.Folder = "../oak" },
		"bad kind":         func(r *LinkReference) { r.Kind = "run" },
		"empty subject":    func(r *LinkReference) { r.Subject = "" },
		"multiline subj":   func(r *LinkReference) { r.Subject = "a\nb" },
		"long subject":     func(r *LinkReference) { r.Subject = strings.Repeat("a", 201) },
		"bad origin":       func(r *LinkReference) { r.Origin = "mail\nrelay" },
		"no time":          func(r *LinkReference) { r.ReceivedAt = 0 },
		"no items":         func(r *LinkReference) { r.Items = nil },
		"too many items":   func(r *LinkReference) { r.Items = make([]LinkReferenceItem, 21) },
		"empty title":      func(r *LinkReference) { r.Items[0].Title = " " },
		"control in gist":  func(r *LinkReference) { r.Items[0].Gist = "a\x1bb" },
		"long gist":        func(r *LinkReference) { r.Items[0].Gist = strings.Repeat("g", 1501) },
		"long why":         func(r *LinkReference) { r.Items[0].Why = strings.Repeat("w", 801) },
		"long first step":  func(r *LinkReference) { r.Items[0].FirstStep = strings.Repeat("f", 501) },
		"bad utf8":         func(r *LinkReference) { r.Items[0].Why = "\xff" },
		"js url":           func(r *LinkReference) { r.Items[0].URL = "javascript:alert(1)" },
		"relative url":     func(r *LinkReference) { r.Items[0].URL = "/paper" },
		"userinfo url":     func(r *LinkReference) { r.Items[0].URL = "https://u:p@example.org/" },
		"long url":         func(r *LinkReference) { r.Items[0].URL = "https://example.org/" + strings.Repeat("a", 2048) },
		"line sep in gist": func(r *LinkReference) { r.Items[0].Gist = "a b" },
	} {
		t.Run(name, func(t *testing.T) {
			r := testReference()
			r.Items = append([]LinkReferenceItem(nil), r.Items...)
			change(&r)
			assert.Error(t, r.Valid())
		})
	}
}

func TestLinkDecodeReferenceIsStrict(t *testing.T) {
	raw, err := json.Marshal(testReference())
	require.NoError(t, err)
	got, err := LinkDecodeReference(raw)
	require.NoError(t, err)
	assert.Equal(t, testReference(), got)

	extra := strings.Replace(string(raw), `"kind"`, `"run":true,"kind"`, 1)
	_, err = LinkDecodeReference([]byte(extra))
	assert.Error(t, err)
	_, err = LinkDecodeReference(append(raw, []byte(` {}`)...))
	assert.Error(t, err)
	_, err = LinkDecodeReference(make([]byte, linkMaxBody+1))
	assert.Error(t, err)
}

func TestLinkReferenceAtTheCapsFitsOneEnvelope(t *testing.T) {
	r := testReference()
	r.Items = nil
	for i := 0; i < linkReferenceItemLimit; i++ {
		r.Items = append(r.Items, LinkReferenceItem{Title: strings.Repeat("t", 200), Gist: strings.Repeat("g", 1500), Why: strings.Repeat("w", 800), FirstStep: strings.Repeat("f", 500)})
	}
	assert.Error(t, r.Valid(), "every field at its cap is more than one message holds")
	for len(r.Items) > 1 && r.Valid() != nil {
		r.Items = r.Items[:len(r.Items)-1]
	}
	require.NoError(t, r.Valid())
	raw, err := json.Marshal(r)
	require.NoError(t, err)
	for len(raw) < linkReferenceJSONLimit-10 {
		r.Items[len(r.Items)-1].Title += "x"
		if r.Valid() != nil {
			r.Items[len(r.Items)-1].Title = r.Items[len(r.Items)-1].Title[:len(r.Items[len(r.Items)-1].Title)-1]
			break
		}
		raw, _ = json.Marshal(r)
	}
	_, key, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	e, err := LinkSign(key, "machine-one", linkHubDirection, "reference", r, time.Now())
	require.NoError(t, err)
	raw, err = json.Marshal(e)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(raw), linkMaxBody, "the largest valid reference must fit one link envelope")
}

func runReferenceLoop(t *testing.T, fx *streamFixture, opts LinkStreamOptions) (LinkStreamReport, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan struct {
		report LinkStreamReport
		err    error
	}, 1)
	go func() {
		report, err := LinkStreamLoop(ctx, opts)
		done <- struct {
			report LinkStreamReport
			err    error
		}{report, err}
	}()
	require.Eventually(t, func() bool {
		fx.hub.mu.Lock()
		defer fx.hub.mu.Unlock()
		return len(fx.hub.refAck) == 1
	}, 3*time.Second, 10*time.Millisecond)
	cancel()
	got := <-done
	return got.report, got.err
}

func TestLinkStreamReferenceReceipts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		refuse bool
		want   string
	}{
		{name: "accepted", want: "ref-one:accepted:"},
		{name: "refused", refuse: true, want: "ref-one:refused:references_off"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newStreamFixture(t)
			ref := testReference()
			fx.hub.reference = &ref
			opts := fx.options()
			opts.Reference = func(got LinkReference) error {
				assert.Equal(t, ref.ReferenceID, got.ReferenceID)
				assert.Equal(t, ref.Items, got.Items)
				if tc.refuse {
					return pres.Err("references_off")
				}
				return nil
			}
			// The counters are not checked: the hub records the receipt
			// before the client counts it, so a cancel can land between.
			_, err := runReferenceLoop(t, fx, opts)
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			fx.hub.mu.Lock()
			assert.Equal(t, []string{tc.want}, fx.hub.refAck)
			fx.hub.mu.Unlock()
		})
	}
}

func TestLinkStreamRefusesReferenceOnAnotherStream(t *testing.T) {
	fx := newStreamFixture(t)
	ref := testReference()
	fx.hub.reference = &ref
	fx.hub.refStream = "some-other-stream"
	called := false
	opts := fx.options()
	opts.Reference = func(LinkReference) error { called = true; return nil }
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := linkStreamSession(ctx, opts)
	require.Error(t, err)
	assert.True(t, LinkRefusalOf(err), err)
	assert.False(t, called)
}

func TestLinkStreamRefusesReferenceWithoutHandler(t *testing.T) {
	fx := newStreamFixture(t)
	ref := testReference()
	fx.hub.reference = &ref
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := linkStreamSession(ctx, fx.options())
	require.Error(t, err)
	assert.True(t, LinkRefusalOf(err), err)
}

func TestLinkStreamRefusesWrongReferenceAcknowledgement(t *testing.T) {
	fx := newStreamFixture(t)
	ref := testReference()
	fx.hub.reference = &ref
	fx.hub.refAckKind = "prompt.acknowledged"
	opts := fx.options()
	opts.Reference = func(LinkReference) error { return nil }
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := linkStreamSession(ctx, opts)
	require.Error(t, err)
	assert.True(t, LinkRefusalOf(err), err)
}

func TestLinkStreamFrameRefusesRepeatedReferenceID(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	ref := testReference()
	e, err := LinkSign(key, "machine-one", linkHubDirection, "reference", ref, time.Now())
	require.NoError(t, err)
	raw, _ := json.Marshal(e)
	frame := map[string]string{"event": "link", "id": e.ID, "data": string(raw)}
	seen := &linkSeenIDs{}
	first := linkStreamFrame(frame, true, true, pub, "machine-one", seen)
	require.NoError(t, first.err)
	require.NotNil(t, first.ref)
	second := linkStreamFrame(frame, true, true, pub, "machine-one", seen)
	assert.Error(t, second.err)

	bad := ref
	bad.Kind = "run"
	e, err = LinkSign(key, "machine-one", linkHubDirection, "reference", bad, time.Now())
	require.NoError(t, err)
	raw, _ = json.Marshal(e)
	got := linkStreamFrame(map[string]string{"event": "link", "id": e.ID, "data": string(raw)}, true, true, pub, "machine-one", seen)
	assert.Error(t, got.err)
	assert.Nil(t, got.ref)
}
