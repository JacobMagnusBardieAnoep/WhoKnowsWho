package main

import (
	"strconv"
	"strings"
	"time"
)

// botToken is our product token. robots.txt groups addressed to it win over the "*" group.
const botToken = "whoknowsbot"

// robotsRule is one Allow or Disallow line.
type robotsRule struct {
	allow   bool
	pattern string
}

// robotsRules is what one host's robots.txt says about us (RFC 9309).
type robotsRules struct {
	rules      []robotsRule
	crawlDelay time.Duration
	// unavailable is set when robots.txt could not be read (5xx or network error). RFC 9309
	// says to treat the whole site as disallowed then, so nothing on the host is fetched.
	unavailable bool
}

// allowed reports whether we may fetch a path (with its query, if any). The rule with the
// longest pattern wins; when an Allow and a Disallow match equally well, Allow wins. A path
// that no rule matches is allowed.
func (r *robotsRules) allowed(path string) bool {
	if r.unavailable {
		return false
	}
	best := -1
	allow := true
	for _, rule := range r.rules {
		if !matchRobotsPattern(rule.pattern, path) {
			continue
		}
		n := len(rule.pattern)
		if n > best || (n == best && rule.allow) {
			best = n
			allow = rule.allow
		}
	}
	return allow
}

// robotsGroup is a run of User-agent lines and the rules that follow them.
type robotsGroup struct {
	agents   []string
	rules    []robotsRule
	delay    time.Duration
	hasRules bool // a rule or Crawl-delay line was seen, so the next User-agent starts a new group
}

// parseRobots reads a robots.txt file and returns the rules that apply to WhoKnowsBot: the
// groups naming it, or else the groups for "*".
func parseRobots(content string) *robotsRules {
	var groups []*robotsGroup
	var cur *robotsGroup
	for _, line := range strings.Split(strings.TrimPrefix(content, "\xef\xbb\xbf"), "\n") {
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
			if cur == nil || cur.hasRules {
				cur = &robotsGroup{}
				groups = append(groups, cur)
			}
			cur.agents = append(cur.agents, strings.ToLower(value))
		case "allow", "disallow":
			if cur == nil {
				continue
			}
			cur.hasRules = true
			if value != "" { // "Disallow:" with no path allows everything, which is the default
				cur.rules = append(cur.rules, robotsRule{allow: key == "allow", pattern: value})
			}
		case "crawl-delay":
			if cur == nil {
				continue
			}
			cur.hasRules = true
			if seconds, err := strconv.ParseFloat(value, 64); err == nil && seconds > 0 && seconds < 3600 {
				cur.delay = time.Duration(seconds * float64(time.Second))
			}
		}
	}

	result := &robotsRules{}
	for _, agent := range []string{botToken, "*"} {
		found := false
		for _, g := range groups {
			for _, a := range g.agents {
				if a == agent {
					found = true
					result.rules = append(result.rules, g.rules...)
					result.crawlDelay = max(result.crawlDelay, g.delay)
					break
				}
			}
		}
		if found {
			break
		}
	}
	return result
}

// matchRobotsPattern reports whether path starts with pattern, where "*" matches any run of
// characters and a final "$" anchors the pattern to the end of the path.
func matchRobotsPattern(pattern, path string) bool {
	anchored := strings.HasSuffix(pattern, "$")
	pattern = strings.TrimSuffix(pattern, "$")
	pi, si := 0, 0
	star, mark := -1, 0 // last "*" seen in the pattern, and where in path its match currently ends
	for {
		switch {
		case pi == len(pattern):
			if !anchored || si == len(path) {
				return true
			}
		case pattern[pi] == '*':
			star, mark = pi, si
			pi++
			continue
		case si < len(path) && pattern[pi] == path[si]:
			pi++
			si++
			continue
		}
		// Mismatch (or pattern used up but path must end here): let the last "*" take one more character
		if star < 0 || mark >= len(path) {
			return false
		}
		mark++
		si = mark
		pi = star + 1
	}
}
