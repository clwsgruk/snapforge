package databranch

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestScanInventoryBindsRunAndSafeRepositoryList(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		runID := int64(hegel.Draw(ht, hegel.Integers(1, 1<<30)))
		names := hegel.Draw(ht, hegel.Lists(hegel.Integers(0, 100)).MinSize(1).MaxSize(operation.MaxScanRepositories))

		pin := ScanInventoryPin{
			RunID: runID, Inventory: operation.ScanInventory{
				Source: "https://github.com/snapcrafters/tokenator/blob/HEAD/tokenator.yaml",
				Digest: operation.PayloadDigest([]byte(fmt.Sprint(names))), FetchedAt: time.Unix(runID, 0).UTC(),
			},
		}
		for i, n := range names {
			pin.Repositories = append(pin.Repositories, fmt.Sprintf("snapcrafters/Snap-%d-%d", i, n))
		}

		data, err := pin.Encode()
		if err != nil {
			ht.Fatal(err)
		}

		got, err := DecodeScanInventory(data, runID)
		if err != nil || !reflect.DeepEqual(got, pin) {
			ht.Fatalf("valid pin changed: %+v %v", got, err)
		}

		switch hegel.Draw(ht, hegel.Integers(0, 10)) {
		case 0:
			runID++
		case 1:
			pin.Inventory.Source = "https://github.com@elsewhere.invalid/tokenator"
		case 2:
			pin.Inventory.Digest = "sha256:aa"
		case 3:
			pin.Inventory.FetchedAt = time.Time{}
		case 4:
			pin.Inventory.FetchedAt = pin.Inventory.FetchedAt.Add(time.Nanosecond)
		case 5:
			pin.Repositories = append(pin.Repositories, strings.ToLower(pin.Repositories[0]))
		case 6:
			pin.Repositories = []string{"elsewhere/substitute"}
		case 7:
			pin.Repositories = nil
		case 8:
			pin.RunID, runID = 0, 0
		case 9:
			pin.Repositories = make([]string, operation.MaxScanRepositories+1)
		case 10:
			pin.Inventory.FetchedAt = pin.Inventory.FetchedAt.In(time.FixedZone("offset", 3600))
		}

		data, err = EncodeRecord(pin)
		if err != nil {
			ht.Fatal(err)
		}

		if _, err := DecodeScanInventory(data, runID); err == nil {
			ht.Fatal("accepted changed inventory coordinates or contents")
		}
	}, hegel.WithTestCases(1000))
}

func TestScanInventoryRejectsUnexpectedOrOversizedJSON(t *testing.T) {
	pin := ScanInventoryPin{
		RunID: 42, Repositories: []string{"snapcrafters/example"},
		Inventory: operation.ScanInventory{
			Source:    "https://github.com/snapcrafters/tokenator/blob/HEAD/tokenator.yaml",
			FetchedAt: time.Unix(42, 0).UTC(), Digest: operation.PayloadDigest([]byte("inventory")),
		},
	}

	good, err := pin.Encode()
	if err != nil {
		t.Fatal(err)
	}

	for _, data := range [][]byte{
		bytes.Replace(good, []byte("{"), []byte(`{"extra":true,`), 1),
		append(append([]byte(nil), good...), []byte("{}")...),
		append(bytes.Repeat([]byte{' '}, MaxScanInventoryBytes), good...),
	} {
		if _, err := DecodeScanInventory(data, 42); err == nil {
			t.Fatal("accepted invalid inventory JSON")
		}
	}

	pin.Inventory.Source += strings.Repeat("a", MaxScanInventoryBytes)
	if _, err := pin.Encode(); err == nil {
		t.Fatal("serialized a pin that exceeds the reader bound")
	}
}
