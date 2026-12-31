package assistant

import (
	"os"
	"strconv"
	"strings"
)

// Access is shared by the console feature flags and server-side enforcement.
func Access(uid int64) string {
	if os.Getenv("STANDER_ASSISTANT") != "1" {
		return ""
	}
	list := os.Getenv("STANDER_ASSISTANT_WRITERS")
	if list == "*" || strings.Contains(","+list+",", ","+strconv.FormatInt(uid, 10)+",") {
		return "propose"
	}
	return "diagnose"
}
