package policy

import (
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

var sensitive = regexp.MustCompile("(?i)(password|secret|token|bearer|api[-_ ]?key|x-key|密钥|密码|口令|私钥|://|@|[a-z0-9_-]{28,}|[a-z0-9-]+[.][a-z]{2,}|([0-9]{1,3}[.]){3}[0-9]{1,3}|[a-f0-9]{1,4}::|::[a-f0-9]{1,4}|([a-f0-9]{1,4}:){3,}[a-f0-9]{1,4})")
var identifier = regexp.MustCompile("^[a-z][a-z0-9_-]{0,47}$")

func Name(s string) bool { return identifier.MatchString(s) }

func Safe(s string) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= 1000 && !sensitive.MatchString(s)
}

func Endpoint(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.User == nil && u.Hostname() != "" && (u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1"))
}

func Proposal(mode, action string) bool {
	return (mode == "pause" || mode == "resume") && mode == action
}
