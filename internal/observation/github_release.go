package observation

import (
	"regexp"
	"strings"
)

var publicReleaseURL = regexp.MustCompile(`^https://api\.github\.com/repos/[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+/releases(/latest|\?per_page=([1-9][0-9]?|100))?$`)

// PublicReleaseURL recognizes a literal, credential-free GitHub REST release
// list or latest-release URL. Only the public page size may appear in a query.
func PublicReleaseURL(raw string) bool {
	return publicReleaseURL.MatchString(raw) && !strings.Contains(raw, "/../") && !strings.Contains(raw, "/./")
}
