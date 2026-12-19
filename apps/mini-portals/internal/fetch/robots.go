package fetch

import (
	"strings"
)

// robots holds a robots.txt's rules by lower-case user agent token.
type robots map[string][]robotsRule

type robotsRule struct {
	allow   bool
	pattern string
}

// parseRobots reads a robots.txt as RFC 9309 describes: a group of
// user-agent lines is followed by its allow and disallow rules.
func parseRobots(text string) robots {
	rules := robots{}
	var agents []string
	inRules := false
	for _, line := range strings.Split(text, "\n") {
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		switch key {
		case "user-agent":
			if inRules {
				agents, inRules = nil, false
			}
			agents = append(agents, strings.ToLower(value))
		case "allow", "disallow":
			inRules = true
			if value == "" {
				continue
			}
			for _, agent := range agents {
				rules[agent] = append(rules[agent], robotsRule{allow: key == "allow", pattern: value})
			}
		}
	}
	return rules
}

// allows tells whether a robot named token may read path: the longest
// matching rule decides, and allow wins a tie. Without rules for token,
// the rules for * apply.
func (r robots) allows(token, path string) bool {
	rules, ok := r[strings.ToLower(token)]
	if !ok {
		rules = r["*"]
	}
	longest, allowed := -1, true
	for _, rule := range rules {
		if !matches(rule.pattern, path) {
			continue
		}
		n := len(rule.pattern)
		if n > longest || (n == longest && rule.allow) {
			longest, allowed = n, rule.allow
		}
	}
	return allowed
}

// matches tells whether path starts with pattern, where * stands for any
// characters and a final $ anchors the pattern at the end of the path.
func matches(pattern, path string) bool {
	anchored := strings.HasSuffix(pattern, "$")
	if anchored {
		pattern = pattern[:len(pattern)-1]
	}
	parts := strings.Split(pattern, "*")
	if !strings.HasPrefix(path, parts[0]) {
		return false
	}
	rest := path[len(parts[0]):]
	for i, part := range parts[1:] {
		last := i == len(parts)-2
		if last && anchored {
			return strings.HasSuffix(rest, part)
		}
		j := strings.Index(rest, part)
		if j < 0 {
			return false
		}
		rest = rest[j+len(part):]
	}
	return !anchored || rest == ""
}

// robotsToken is the product token of a user agent, the name a robots.txt
// addresses: "MiniPortals" for "MiniPortals/1 (…)".
func robotsToken(userAgent string) string {
	token, _, _ := strings.Cut(userAgent, "/")
	token, _, _ = strings.Cut(token, " ")
	return token
}
