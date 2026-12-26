// Package ext supplies the host-side extension contract. It has no database access.
package ext

import (
	sdk "aiapigo/sdk/go"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const HostVersion = "1.0.0"

var (
	ErrPolicy   = errors.New("extension policy denied")
	ErrRemote   = errors.New("plugin unavailable")
	ErrBusy     = errors.New("plugin busy")
	namePattern = regexp.MustCompile("^[a-z0-9][a-z0-9-]{1,63}$")
	pathPattern = regexp.MustCompile("^/[a-zA-Z0-9/_-]{1,100}$")
	semver      = regexp.MustCompile("^(0|[1-9][0-9]{0,7})[.](0|[1-9][0-9]{0,7})[.](0|[1-9][0-9]{0,7})$")
)

type rule struct {
	Action, Scope string
	MaxMS         int
}

var policy = map[string]rule{
	"notifier": {"send", "alert.send", 3000},
	"exporter": {"export", "export.read", 30000},
	"risk":     {"augment", "risk.augment", 200},
	"billing":  {"pricing", "billing.pricing", 100},
	"protocol": {"convert", "protocol.convert", 3000},
	"provider": {"adapt", "provider.credential.use", 3000},
	"ops":      {"action", "ops.action", 5000},
}

func compatible(v string) bool {
	if !semver.MatchString(v) {
		return false
	}
	for i, n := range strings.Split(v, ".") {
		a, _ := strconv.Atoi(n)
		b, _ := strconv.Atoi(strings.Split(HostVersion, ".")[i])
		if a != b {
			return a < b
		}
	}
	return true
}
func Validate(m sdk.Manifest) error {
	if m.API != "v1" || !namePattern.MatchString(m.Name) || !semver.MatchString(m.Version) || !compatible(m.Minimum) || len(m.Capabilities) == 0 {
		return ErrPolicy
	}
	used := map[string]bool{}
	for _, c := range m.Capabilities {
		r, ok := policy[c.Type]
		if !ok || used[c.Type] || !pathPattern.MatchString(c.Path) || strings.Contains(c.Path, "//") || c.Timeout < 100 || c.Timeout > r.MaxMS || !slices.Equal(c.Actions, []string{r.Action}) || !slices.Equal(c.Scopes, []string{r.Scope}) {
			return ErrPolicy
		}
		used[c.Type] = true
	}
	return nil
}
func Approved(m sdk.Manifest, grants []string) bool {
	if Validate(m) != nil || len(grants) == 0 {
		return false
	}
	for _, g := range grants {
		if !slices.ContainsFunc(m.Capabilities, func(c sdk.Capability) bool { return c.Scopes[0] == g }) {
			return false
		}
	}
	return true
}
func Resolve(m sdk.Manifest, grants []string, capability, action string) (sdk.Capability, error) {
	if Approved(m, grants) {
		for _, c := range m.Capabilities {
			if c.Type == capability && c.Actions[0] == action && slices.Contains(grants, c.Scopes[0]) {
				return c, nil
			}
		}
	}
	return sdk.Capability{}, ErrPolicy
}
