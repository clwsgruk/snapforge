package databranch

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

type scanTestMember struct {
	path string
	body []byte
	mode os.FileMode
}

func scanTestZIP(t testing.TB, members []scanTestMember) []byte {
	t.Helper()

	var buf bytes.Buffer

	w := zip.NewWriter(&buf)

	for _, m := range members {
		header := zip.FileHeader{Name: m.path, Method: zip.Store, Comment: "upload metadata"}
		header.SetMode(m.mode)

		member, err := w.CreateHeader(&header)
		if err != nil {
			t.Fatal(err)
		}

		if _, err := member.Write(m.body); err != nil {
			t.Fatal(err)
		}
	}

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

func scanTestZIPFiles(t testing.TB, data []byte) map[string]*zip.File {
	t.Helper()

	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}

	files := make(map[string]*zip.File, len(archive.File))
	for _, file := range archive.File {
		files[file.Name] = file
	}

	return files
}

func makeScanMembers(t testing.TB, complete []bool, pad int) ([]operation.ScanRepositoryRef, []scanTestMember, []operation.RepositoryScan) {
	t.Helper()

	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	refs := make([]operation.ScanRepositoryRef, 0, len(complete))
	members := make([]scanTestMember, 0, len(complete))

	results := make([]operation.RepositoryScan, 0, len(complete))
	for i, ok := range complete {
		name := fmt.Sprintf("snapcrafters/repo-%d", i)

		r := operation.RepositoryScan{Repository: name, Complete: ok}
		if ok {
			r.Observation = &observation.Observation{
				SchemaVersion: 3, CollectedAt: at.Format(time.RFC3339), RepositorySource: "inventory", Repositories: []string{name},
			}
		} else {
			r.Reason = "collection timed out"
		}

		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}

		// Whitespace is significant to the producer digest.
		data = bytes.ReplaceAll(data, []byte("snapcrafters/"), []byte(`snapcrafters\/`))
		data = append(bytes.Repeat([]byte(" "), pad), data...)
		path := fmt.Sprintf("repositories/%x.json", sha256.Sum256([]byte(name)))
		members = append(members, scanTestMember{path: path, body: data})
		results = append(results, r)
		refs = append(refs, operation.ScanRepositoryRef{Repository: name, Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(data)), CollectedAt: at, Complete: ok, Reason: r.Reason})
	}

	return refs, members, results
}

func TestScanArchivePublishesOnlyExactManifestMembers(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		states := hegel.Draw(ht, hegel.Lists(hegel.Booleans()).MaxSize(operation.MaxScanRepositories))
		pad := hegel.Draw(ht, hegel.Integers(0, 300))
		checkScanArchive(ht, states, pad)
	}, hegel.WithTestCases(1000))
	checkScanArchive(t, make([]bool, operation.MaxScanRepositories), 3)
}

func checkScanArchive(t testing.TB, states []bool, pad int) {
	t.Helper()
	refs, members, want := makeScanMembers(t, states, pad)

	uploaded := slices.Clone(members)
	slices.Reverse(uploaded)
	files := scanTestZIPFiles(t, scanTestZIP(t, uploaded))

	bundle, got, err := PackScanObservations(refs, files)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("packed results = %v, wanted %v, err = %v", got, want, err)
	}

	archived := scanTestZIPFiles(t, bundle)
	if len(archived) != len(refs) {
		t.Fatalf("packed %d members, want %d", len(archived), len(refs))
	}

	for _, member := range members {
		file := archived[member.path]
		if file == nil || file.Comment != "" || len(file.Extra) != 0 {
			t.Fatalf("unexpected published header for %s", member.path)
		}

		r, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}

		payload, err := io.ReadAll(r)

		closeErr := r.Close()
		if err != nil || closeErr != nil || !bytes.Equal(member.body, payload) {
			t.Fatalf("published bytes changed for %s, errors %v %v", member.path, err, closeErr)
		}
	}

	decoded, err := decodeScanObservations(bundle, refs)
	if err != nil || !reflect.DeepEqual(decoded, want) {
		t.Fatalf("restored results = %v, wanted %v, err = %v", decoded, want, err)
	}
}

func TestScanArchiveRejectsChangedOrUnboundMembers(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		states := hegel.Draw(ht, hegel.Lists(hegel.Booleans()).MinSize(1).MaxSize(operation.MaxScanRepositories))
		refs, members, _ := makeScanMembers(ht, states, 0)
		index := hegel.Draw(ht, hegel.Integers(0, len(members)-1))
		member := &members[index]

		switch hegel.Draw(ht, hegel.Integers(0, 10)) {
		case 0:
			member.body = append(member.body, ' ')
		case 1:
			member.path = "../unbound"
		case 2:
			members = slices.Delete(members, index, index+1)
		case 3:
			members = append(members, *member)
		case 4:
			member.mode = os.ModeSymlink | 0o777
		case 5:
			member.mode = os.ModeNamedPipe | 0o600
		case 6:
			member.body = append(member.body, []byte(strings.Repeat(" ", operation.MaxRepositoryScanBytes))...)
			refs[index].Digest = operation.PayloadDigest(member.body)
		case 7:
			members = append(members, scanTestMember{path: "extra.json", body: []byte("{}")})
		case 8:
			refs[index].Complete = !refs[index].Complete
		case 9:
			member.body = bytes.Replace(member.body, []byte("{"), []byte(`{"unexpected":"text",`), 1)
			refs[index].Digest = operation.PayloadDigest(member.body)
		case 10:
			members = append(members, *member)
			refs = append(refs, operation.ScanRepositoryRef{Repository: "snapcrafters/missing"})
		}

		if decoded, err := decodeScanObservations(scanTestZIP(ht, members), refs); err == nil || decoded != nil {
			ht.Fatalf("accepted mutated scan members: %v", decoded)
		}
	}, hegel.WithTestCases(1000))
}

func TestScanArchiveSizeLimits(t *testing.T) {
	refs, members, _ := makeScanMembers(t, []bool{false}, 0)

	padding := operation.MaxRepositoryScanBytes - len(members[0].body)
	for _, extra := range []int{0, 1} {
		bounded := slices.Clone(members)
		bounded[0].body = append(bytes.Repeat([]byte(" "), padding+extra), bounded[0].body...)
		refs[0].Digest = operation.PayloadDigest(bounded[0].body)

		_, err := decodeScanObservations(scanTestZIP(t, bounded), refs)
		if (err == nil) != (extra == 0) {
			t.Fatalf("decode member of size %d: %v", len(bounded[0].body), err)
		}
	}

	for _, bad := range [][]byte{nil, {}, {'P', 'K'}, scanTestZIP(t, nil)[:15]} {
		if decoded, err := decodeScanObservations(bad, nil); err == nil || decoded != nil {
			t.Fatal("missing or truncated ZIP represented a valid empty archive")
		}
	}

	zip := scanTestZIP(t, members)
	oversized := append(make([]byte, operation.MaxScanResultBytes+1), zip...)

	refs[0].Digest = operation.PayloadDigest(members[0].body)
	if _, err := decodeScanObservations(oversized, refs); err == nil {
		t.Fatal("accepted oversized ZIP")
	}
}
