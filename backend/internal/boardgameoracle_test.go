package internal

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// A minimal BGO batch response: input "0" is the pricehistory.list array,
// input "1" is the pricestats.get summary object. One history point has min 0
// and must be dropped by compaction.
const bgoPricingFixture = `[
  {"result":{"data":[
    {"id":"a","dt":"2026-03-01T00:00:00.000Z","max":110,"mean":95.0,"min":77.5,"min_st":"Gamerholic"},
    {"id":"b","dt":"2026-03-02T00:00:00.000Z","max":116.4,"mean":95.8,"min":80.2,"min_st":"Gamerholic"},
    {"id":"c","dt":"2026-03-03T00:00:00.000Z","max":0,"mean":0,"min":0,"min_st":""},
    {"id":"d","dt":"2026-03-04T00:00:00.000Z","max":120,"mean":99.0,"min":82.9,"min_st":"Store2"}
  ]}},
  {"result":{"data":{"id":"sum1","latest":{"min":82.9,"max":120,"mean":99.0,"median":99.0}}}}
]`

func mustTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestBGOPriceResult_ParsesHistoryAndSummary(t *testing.T) {
	var responses []BGOPriceResponse
	if err := json.Unmarshal([]byte(bgoPricingFixture), &responses); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}
	if len(responses) != 2 {
		t.Fatalf("expected 2 responses, got %d", len(responses))
	}
	if got := len(responses[0].Result.History); got != 4 {
		t.Errorf("history length = %d, want 4 (raw points, before compaction)", got)
	}
	if responses[1].Result.PriceSummary.ID != "sum1" {
		t.Errorf("summary ID = %q, want \"sum1\"", responses[1].Result.PriceSummary.ID)
	}
}

func TestCompactPriceHistory_DropsZerosAndRounds(t *testing.T) {
	points := []BGOPricePoint{
		{Date: mustTime("2026-03-01T00:00:00.000Z"), MinPrice: 77.5},
		{Date: mustTime("2026-03-02T00:00:00.000Z"), MinPrice: 80.2},
		{Date: mustTime("2026-03-03T00:00:00.000Z"), MinPrice: 0},
		{Date: mustTime("2026-03-04T00:00:00.000Z"), MinPrice: 82.9},
	}

	got := compactPriceHistory(points)

	if len(got) != 3 {
		t.Fatalf("compacted length = %d, want 3 (zero dropped)", len(got))
	}
	if got[0].Date != "2026-03-01" || got[0].Price != 78 {
		t.Errorf("point 0 = %+v, want {Date:2026-03-01, Price:78}", got[0])
	}
	if got[2].Date != "2026-03-04" || got[2].Price != 83 {
		t.Errorf("point 2 = %+v, want {Date:2026-03-04, Price:83}", got[2])
	}
}

func TestMergeBGOResponses(t *testing.T) {
	const summary = `{"result":{"data":{"id":"sum1","latest":{"min":80}}}}`
	const year = `{"result":{"data":[{"dt":"2026-01-04T00:00:00.000Z","min":70},{"dt":"2026-01-11T00:00:00.000Z","min":71}]}}`

	for _, tc := range []struct {
		name, first string
		wantHistory int
	}{
		{"all present", `{"result":{"data":[{"dt":"2026-03-01T00:00:00.000Z","min":80}]}}`, 1},
		{"no recent history", `{"result":{"data":[]}}`, 0},
		{"recent history failed", `{"error":{"message":"nope"}}`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var responses []BGOPriceResponse
			body := "[" + tc.first + "," + summary + "," + year + "]"
			if err := json.Unmarshal([]byte(body), &responses); err != nil {
				t.Fatal(err)
			}

			got := mergeBGOResponses(responses, "abc")

			if len(got.History) != tc.wantHistory {
				t.Errorf("history has %d points, want %d", len(got.History), tc.wantHistory)
			}
			if len(got.YearHistory) != 2 {
				t.Errorf("year history has %d points, want 2", len(got.YearHistory))
			}
			if got.PriceSummary.ID != "sum1" || got.PriceSummary.BgoId != "abc" {
				t.Errorf("summary = %+v, want ID sum1 and BgoId abc", got.PriceSummary)
			}
		})
	}
}

func offerJSON(id, availability string, price float64) string {
	return fmt.Sprintf(
		`{"id":%q,"availability":%q,"currency":"AUD","price":%v,"merchant":{"name":"Store %s"}}`,
		id, availability, price, id,
	)
}

func offersBody(offers ...string) string {
	return `[{"result":{"data":{"region":"au","items":[` + strings.Join(offers, ",") + `]}}}]`
}

func TestCheapestInStock(t *testing.T) {
	got, err := cheapestInStock([]byte(offersBody(
		offerJSON("a", "out_of_stock", 40),
		offerJSON("b", "preorder", 45),
		offerJSON("c", "in_stock", 60),
		offerJSON("d", "in_stock", 55),
		offerJSON("e", "in_stock", 0),
	)))
	if err != nil {
		t.Fatal(err)
	}
	want := BGOOffer{ID: "d", Store: "Store d", Currency: "AUD", Price: 55}
	if got == nil || *got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}

	got, err = cheapestInStock([]byte(offersBody(offerJSON("a", "out_of_stock", 40))))
	if got != nil || err != nil {
		t.Errorf("nothing in stock: got %+v, %v, want nil, nil", got, err)
	}

	got, err = cheapestInStock([]byte(offersBody()))
	if got != nil || err != nil {
		t.Errorf("no offers: got %+v, %v, want nil, nil", got, err)
	}

	for _, body := range []string{
		`[{"error":{}}]`,
		`[]`,
		`<html>`,
		// These would otherwise look like "nothing in stock" if the format changed.
		`[{"result":{"data":{"offers":[]}}}]`,
		offersBody(offerJSON("a", "InStock", 55)),
		offersBody(`{"id":"a","stock":"in_stock","price":55}`),
		offersBody(`{"id":"a","availability":"in_stock","amount":55}`),
		offersBody(`{"offer_id":"a","availability":"in_stock","price":55}`),
	} {
		if _, err := cheapestInStock([]byte(body)); err == nil {
			t.Errorf("%s: want an error", body)
		}
	}
}
