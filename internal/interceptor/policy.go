package interceptor

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Action represents a policy or user decision for an intercepted command.
type Action string

const (
	ActionAllow    Action = "ALLOW"
	ActionAsk      Action = "ASK"
	ActionDeny     Action = "DENY"
	ActionRollback Action = "ROLLBACK"
)

// Rule is a single compiled policy rule.
type Rule struct {
	Pattern string `yaml:"pattern"`
	Action  Action `yaml:"action"`
	Reason  string `yaml:"reason"`
	re      *regexp.Regexp
}

// Policy holds the default action and ordered list of regex rules.
type Policy struct {
	Default Action `yaml:"default"`
	Rules   []Rule `yaml:"rules"`
}

// LoadPolicy reads and parses a YAML policy file from path.
func LoadPolicy(path string) (*Policy, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read policy file %s: %w", path, err)
	}
	return ParsePolicy(data)
}

// ParsePolicy parses YAML policy bytes and compiles all rule regexes.
func ParsePolicy(data []byte) (*Policy, error) {
	var p Policy
	if err := yaml.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("unmarshal policy yaml: %w", err)
	}
	if p.Default == "" {
		p.Default = ActionAllow
	}
	if !isValidPolicyAction(p.Default) {
		return nil, fmt.Errorf("invalid default action %q", p.Default)
	}
	for i := range p.Rules {
		r := &p.Rules[i]
		if !isValidPolicyAction(r.Action) {
			return nil, fmt.Errorf("rule %d (%q): invalid action %q", i, r.Pattern, r.Action)
		}
		re, err := regexp.Compile(r.Pattern)
		if err != nil {
			return nil, fmt.Errorf("rule %d (%q): compile regex: %w", i, r.Pattern, err)
		}
		r.re = re
	}
	return &p, nil
}

// Evaluate checks cmdLine against all rules in order and returns the matched
// Action and reason, or the policy default if no rule matches.
func (p *Policy) Evaluate(cmdLine string) (Action, string) {
	if p == nil {
		return ActionAllow, "no policy configured"
	}
	trimmed := strings.TrimSpace(cmdLine)
	for _, r := range p.Rules {
		if r.re != nil && r.re.MatchString(trimmed) {
			reason := r.Reason
			if reason == "" {
				reason = "matched rule: " + r.Pattern
			}
			return r.Action, reason
		}
	}
	return p.Default, "default policy"
}

func isValidPolicyAction(a Action) bool {
	switch a {
	case ActionAllow, ActionAsk, ActionDeny:
		return true
	default:
		return false
	}
}
