package release

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var (
	dashboardImage = imageRepository(fixtureSource.Repository, "dashboard") + "@sha256:" + strings.Repeat("b", 64)
	agentImage     = imageRepository(fixtureSource.Repository, "agent") + "@sha256:" + strings.Repeat("c", 64)
)

func TestAssembleReleaseArtifacts(t *testing.T) {
	t.Parallel()

	root, binaries := artifactFixture(t)
	if err := fixtureSource.Assemble(root, dashboardImage, agentImage); err != nil {
		t.Fatalf("assemble release: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(root, manifestFile))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}

	var manifest Manifest

	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatalf("decode manifest: %v", err)
	}

	want := Manifest{
		Tag: fixtureSource.Tag, Revision: fixtureSource.Revision, SHA256: binaries[workerBinary],
		DashboardImage: dashboardImage, AgentImage: agentImage,
	}
	if manifest != want {
		t.Fatalf("manifest = %+v, want %+v", manifest, want)
	}

	expectedAssets, err := fixtureSource.expectedAssets(root)
	if err != nil {
		t.Fatalf("hash published assets: %v", err)
	}

	binaries[manifestFile] = fmt.Sprintf("%x", sha256.Sum256(data))
	if !maps.Equal(expectedAssets, binaries) {
		t.Errorf("asset digests = %v, want %v", expectedAssets, binaries)
	}
}

func TestAssembleRequiresBothCorrectBinaries(t *testing.T) {
	t.Parallel()

	for _, file := range []string{workerBinary, dashboardBinary} {
		t.Run(file, func(t *testing.T) {
			t.Parallel()

			root, _ := artifactFixture(t)
			writeFixture(t, root, file, []byte("wrong binary"))

			if err := fixtureSource.Assemble(root, dashboardImage, agentImage); !errors.Is(err, errArtifact) ||
				!strings.Contains(err.Error(), file) {
				t.Errorf("assemble corrupt %s: %v", file, err)
			}
		})
	}
}

func TestAssembleRequiresExactDigestQualifiedImageNames(t *testing.T) {
	t.Parallel()

	cases := []struct{ name, image string }{
		{name: "tag only", image: imageRepository(fixtureSource.Repository, "dashboard") + ":v1.2.3"},
		{name: "wrong role", image: agentImage},
		{name: "wrong repository", image: strings.ReplaceAll(dashboardImage, "clwsgruk", "other")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root, _ := artifactFixture(t)
			if err := fixtureSource.Assemble(root, tc.image, agentImage); !errors.Is(err, errImage) {
				t.Errorf("assemble with mismatched image = %v", err)
			}
		})
	}
}

func artifactFixture(t *testing.T) (string, map[string]string) {
	t.Helper()

	root := t.TempDir()
	worker, dashboard := []byte("worker fixture"), []byte("dashboard fixture")
	binaries := map[string]string{
		workerBinary: fmt.Sprintf("%x", sha256.Sum256(worker)), dashboardBinary: fmt.Sprintf("%x", sha256.Sum256(dashboard)),
	}
	checksums := fmt.Appendf(nil, "%s  %s\n%s  %s\n", binaries[dashboardBinary], dashboardBinary, binaries[workerBinary], workerBinary)
	binaries[checksumsFile] = fmt.Sprintf("%x", sha256.Sum256(checksums))

	writeFixture(t, root, workerBinary, worker)
	writeFixture(t, root, dashboardBinary, dashboard)
	writeFixture(t, root, checksumsFile, checksums)

	return root, binaries
}

func writeFixture(t *testing.T, root, name string, data []byte) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(root, name), data, 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}
