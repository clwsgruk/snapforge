package dashboard

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

func TestEmbeddedDashboardAssets(t *testing.T) {
	bundle, err := fs.Sub(FrontendAssets, "dist")
	if err != nil {
		t.Fatal(err)
	}

	index, err := fs.ReadFile(bundle, "index.html")
	if err != nil {
		t.Fatal(err)
	}

	references := regexp.MustCompile(`(?:src|href)=["']([^"'?#]+\.(js|css))(?:[?#][^"']*)?["']`)
	found := map[string]bool{}

	for _, match := range references.FindAllStringSubmatch(string(index), -1) {
		asset := strings.TrimPrefix(match[1], "/")

		info, err := fs.Stat(bundle, asset)
		if err != nil {
			t.Fatalf("embedded index references %q: %v", asset, err)
		}

		if !info.Mode().IsRegular() || info.Size() == 0 {
			t.Errorf("embedded asset %q is empty or not a file", asset)
		}

		found[match[2]] = true
	}

	if !found["js"] || !found["css"] {
		t.Errorf("embedded index must load JavaScript and CSS, found %v", found)
	}
}
