package captaincode

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	WhenMaxChecks = 1000
	WhenMaxActive = 16
)

type WhenSpec struct {
	TickMS         int    `json:"tick_ms"`
	Checks         int    `json:"checks"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	Repository     string `json:"repository"`
	Branch         string `json:"branch"`
}

func (s WhenSpec) validate() error {
	if s.TickMS < 1000 || s.TickMS > 3600000 || s.Checks < 1 || s.Checks > WhenMaxChecks || s.TimeoutSeconds < 1 || s.TimeoutSeconds > 86400 {
		return fmt.Errorf("/when requires /tick 1000..3600000 milliseconds, /checks 1..1000 and /timeout 1..86400 seconds")
	}
	return nil
}

var whenRepository = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9_.-]{1,100}$`)
var whenBranch = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]{0,254}$`)
var errWhenSyntax = errors.New("conditional syntax")

func validWhenTarget(repo, branch string) bool {
	if !whenRepository.MatchString(repo) || !whenBranch.MatchString(branch) || strings.Contains(branch, "..") || strings.Contains(branch, "//") || strings.HasSuffix(branch, ".") {
		return false
	}
	name := strings.Split(repo, "/")[1]
	if name == "." || name == ".." {
		return false
	}
	for _, part := range strings.Split(branch, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

func ParseWhen(raw string) (Program, bool, error) {
	s := strings.TrimSpace(raw)
	w := slashWord(s)
	if w != "when" && w != "then" && w != "tick" {
		return Program{}, false, nil
	}
	fail := func(message string) (Program, bool, error) { return Program{}, true, fmt.Errorf("/when: %s", message) }
	if w != "when" {
		return fail("/then and /tick belong inside /when")
	}
	if len(s) > 64*1024 {
		return fail("instruction exceeds 64 KiB")
	}
	s = strings.TrimSpace(s[len("/when"):])
	i := -1
	for at := 0; at < len(s); at++ {
		if s[at] == '`' {
			at = skipCode(s, at) - 1
			continue
		}
		if (at == 0 || s[at-1] == ' ' || s[at-1] == '\t') && slashWord(s[at:]) == "then" {
			i = at
			break
		}
	}
	if i < 0 {
		return fail("expected <condition> /then <action>")
	}
	condition, action := strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+len("/then"):])
	if strings.ContainsAny(condition, "\r\n") || len(condition) > 1024 {
		return fail("condition must fit on one line within 1024 bytes")
	}
	spec := WhenSpec{TickMS: 30000, Checks: 100, TimeoutSeconds: 3600}
	fields := strings.Fields(condition)
	seen := map[string]bool{}
	for len(fields) > 0 && strings.HasPrefix(fields[0], "/") {
		option := strings.ToLower(fields[0])
		if option != "/tick" && option != "/checks" && option != "/timeout" {
			return fail("use github branch OWNER/REPO BRANCH; agent conditions are not supported")
		}
		if seen[option] || len(fields) < 2 {
			return fail("each option needs one integer and may occur once")
		}
		seen[option] = true
		value, err := strconv.Atoi(fields[1])
		if err != nil {
			return fail("each option needs an integer")
		}
		switch option {
		case "/tick":
			spec.TickMS = value
		case "/checks":
			spec.Checks = value
		case "/timeout":
			spec.TimeoutSeconds = value
		}
		fields = fields[2:]
	}
	if err := spec.validate(); err != nil {
		return fail(err.Error())
	}
	if len(fields) != 4 || !strings.EqualFold(fields[0], "github") || !strings.EqualFold(fields[1], "branch") || !validWhenTarget(fields[2], fields[3]) {
		return fail("expected github branch OWNER/REPO BRANCH with a literal repository and branch name")
	}
	spec.Repository, spec.Branch = fields[2], fields[3]
	if action == "" {
		return fail("/then needs an action")
	}
	body, err := parseAlt(action, 0)
	if err != nil {
		return fail(err.Error())
	}
	if body.usesOpenShell() {
		return fail("/openshell cannot be a program step")
	}
	return Program{Kind: ProgramWhen, When: &spec, Steps: []Program{body}}, true, nil
}

func (s WhenSpec) String() string {
	return fmt.Sprintf("/when /tick %d /checks %d /timeout %d github branch %s %s", s.TickMS, s.Checks, s.TimeoutSeconds, s.Repository, s.Branch)
}

func WaitWhen(ctx context.Context, spec WhenSpec, probe func(context.Context) (bool, error)) error {
	return waitWhen(ctx, spec, probe, func(ctx context.Context, delay time.Duration) error {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		}
	})
}

func waitWhen(ctx context.Context, spec WhenSpec, probe func(context.Context) (bool, error), pause func(context.Context, time.Duration) error) error {
	if err := spec.validate(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(spec.TimeoutSeconds)*time.Second)
	defer cancel()
	for n := 0; n < spec.Checks; n++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		met, err := probe(ctx)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if met {
			return nil
		}
		if n+1 < spec.Checks {
			if err := pause(ctx, time.Duration(spec.TickMS)*time.Millisecond); err != nil {
				return err
			}
		}
	}
	return fmt.Errorf("condition not met after %d checks", spec.Checks)
}
