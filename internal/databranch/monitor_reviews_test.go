package databranch

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"hegel.dev/go/hegel"
)

func TestActiveMonitorDecisionHoldsRoundTrip(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		want := map[int64]MonitorReviews{}

		for range hegel.Draw(ht, hegel.Integers(0, 6)) {
			id := hegel.Draw(ht, hegel.Integers[int64](1, math.MaxInt64))

			review := MonitorReviews{Attempt: hegel.Draw(ht, hegel.Integers(1, math.MaxInt))}
			for range hegel.Draw(ht, hegel.Integers(0, 4)) {
				subject := hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9][A-Za-z0-9._:-]{0,127}`, true))
				review.Subjects = append(review.Subjects, subject)
			}

			slices.Sort(review.Subjects)
			review.Subjects = slices.Compact(review.Subjects)
			want[id] = review
		}

		data, err := EncodeRecord(want)
		if err != nil {
			ht.Fatal(err)
		}

		got, err := DecodeActiveMonitors(data)
		if err != nil || !reflect.DeepEqual(got, want) {
			ht.Fatalf("decoded %v, %v; want %v", got, err, want)
		}
	})
}

func TestMalformedIndexCannotDiscardDecisionHolds(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		id := hegel.Draw(ht, hegel.Integers[int64](1, math.MaxInt64))
		suffix := hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9]{1,10}`, true))
		a, b := "a"+suffix, "b"+suffix

		record := fmt.Sprintf(`{"attempt":1,"subjects":[%q]}`, a)
		for _, raw := range []string{
			fmt.Sprintf(`{"%d":%s,"%d":{"attempt":2}}`, id, record, id),
			fmt.Sprintf(`{"%d":%s,"0%d":{"attempt":2}}`, id, record, id),
			fmt.Sprintf(`{"%d":{"attempt":1,"subjects":[%q],"Subjects":[%q]}}`, id, a, b),
			fmt.Sprintf(`{"%d":{"attempt":1,"subjects":[%q,%q]}}`, id, b, a),
			fmt.Sprintf(`{"%d":{"attempt":1,"subjects":[%q,%q]}}`, id, a, a),
			fmt.Sprintf(`{"%d":{"attempt":1,"subjects":[%q]}}`, id, strings.Repeat(a[:1], 129)),
			fmt.Sprintf(`{"%d":{"attempt":0}}`, id),
			fmt.Sprintf(`{"0":%s}`, record),
		} {
			if got, err := DecodeActiveMonitors([]byte(raw)); !errors.Is(err, ErrInvalidRecord) || got != nil {
				ht.Fatalf("accepted malformed index %s: %v, %v", raw, got, err)
			}
		}
	})
}
