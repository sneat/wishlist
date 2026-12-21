package internal

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

func TestCheckPriceCoverage(t *testing.T) {
	for _, tc := range []struct {
		expected, received int
		ok                 bool
	}{
		{100, 49, false},
		{100, 50, true},
		{1, 0, false},
		{0, 0, true},
	} {
		if err := checkPriceCoverage(tc.expected, tc.received); (err == nil) != tc.ok {
			t.Errorf("%d of %d: got %v, want ok = %v", tc.received, tc.expected, err, tc.ok)
		}
	}
}

func syncState(t *testing.T, b *Backend) *core.Record {
	t.Helper()
	record, err := b.alertSettingsRecord()
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func recordResult(t *testing.T, b *Backend, syncErr error, daysLater int) {
	t.Helper()
	if err := b.recordSyncResult(syncErr, testNow.AddDate(0, 0, daysLater)); err != nil {
		t.Fatal(err)
	}
}

func TestRecordSyncResult_EmailsRepeatedFailures(t *testing.T) {
	b, box := newAlertBackend(t)
	failure := errors.New("got <b>nothing</b>")

	recordResult(t, b, failure, 0)
	assertSent(t, box, 0)
	if got := syncState(t, b); got.GetInt("failed_runs") != 1 || got.GetString("last_error") != failure.Error() {
		t.Errorf("failed_runs = %d, last_error = %q", got.GetInt("failed_runs"), got.GetString("last_error"))
	}

	recordResult(t, b, failure, 1)
	assertSent(t, box, 1)
	message := box.messages[0]
	if message.Subject != "Wishlist sync has failed 2 times in a row" {
		t.Errorf("subject = %q", message.Subject)
	}
	assertContains(t, message.HTML, "got &lt;b&gt;nothing&lt;/b&gt;", "https://github.com/sneat/wishlist#troubleshooting")
	assertContains(t, message.Text, "got <b>nothing</b>", "https://github.com/sneat/wishlist#troubleshooting")

	recordResult(t, b, failure, 2)
	recordResult(t, b, failure, 7)
	assertSent(t, box, 1)
	recordResult(t, b, failure, 8)
	assertSent(t, box, 2)
}

func TestRecordSyncResult_SuccessResets(t *testing.T) {
	b, box := newAlertBackend(t)
	failure := errors.New("down")

	recordResult(t, b, failure, 0)
	recordResult(t, b, nil, 1)
	recordResult(t, b, failure, 2)
	assertSent(t, box, 0)

	recordResult(t, b, failure, 3)
	assertSent(t, box, 1)

	recordResult(t, b, nil, 4)
	state := syncState(t, b)
	if state.GetInt("failed_runs") != 0 || state.GetString("last_error") != "" || !state.GetDateTime("failure_sent_at").IsZero() {
		t.Errorf("state not cleared: %v", state.PublicExport())
	}

	recordResult(t, b, failure, 5)
	recordResult(t, b, failure, 6)
	assertSent(t, box, 2)
}

func TestRecordSyncResult_RetriesFailureEmail(t *testing.T) {
	b, box := newAlertBackend(t)
	failure := errors.New("down")
	recordResult(t, b, failure, 0)

	box.err = errors.New("smtp down")
	if err := b.recordSyncResult(failure, testNow.AddDate(0, 0, 1)); err == nil {
		t.Error("want an error when the failure email can't be sent")
	}
	state := syncState(t, b)
	if state.GetInt("failed_runs") != 2 || !state.GetDateTime("failure_sent_at").IsZero() {
		t.Errorf("failed_runs = %d, failure_sent_at = %q", state.GetInt("failed_runs"), state.GetString("failure_sent_at"))
	}

	box.err = nil
	recordResult(t, b, failure, 2)
	assertSent(t, box, 1)
}

func TestRecordSyncResult_CountsWithoutEmailing(t *testing.T) {
	for _, tc := range []struct {
		name, override string
		settings       map[string]any
	}{
		{"failure emails off", "", map[string]any{"failure_runs": 0}},
		{"ALERT_EMAIL off", "off", nil},
		{"disabled", "", map[string]any{"enabled": false}},
		{"no recipient", "", map[string]any{"email": ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, box := newAlertBackend(t)
			b.alertEmail = tc.override
			updateAlertSettings(t, b, tc.settings)

			for day := range 3 {
				recordResult(t, b, errors.New("down"), day)
			}

			assertSent(t, box, 0)
			if got := syncState(t, b).GetInt("failed_runs"); got != 3 {
				t.Errorf("failed_runs = %d, want 3", got)
			}
		})
	}
}

func TestRecordSyncResult_LongError(t *testing.T) {
	b, _ := newAlertBackend(t)

	recordResult(t, b, errors.New(strings.Repeat("é", 10000)), 0)

	if got := syncState(t, b).GetInt("failed_runs"); got != 1 {
		t.Errorf("failed_runs = %d, want 1", got)
	}
}

func TestSyncBGGWishlist_Errors(t *testing.T) {
	for _, tc := range []struct {
		name, username string
		status         int
		body           string
	}{
		{"network down", "someone", 0, ""},
		{"empty collection", "someone", http.StatusOK, `<items totalitems="0"></items>`},
		{"no username", "", http.StatusOK, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newTestBackend(t)
			b.username = tc.username
			item := addItem(t, b, "1", nil)
			stubHTTP(t, func(*http.Request) (int, string) { return tc.status, tc.body })

			if _, err := b.syncBGGWishlist(); err == nil {
				t.Error("want an error")
			}

			fresh, err := b.FindRecordById("items", item.Id)
			if err != nil {
				t.Fatal(err)
			}
			if fresh.GetBool("deleted") {
				t.Error("item was removed")
			}
		})
	}
}

// A new game that can't be matched is logged, but it isn't a failed sync.
func TestProcessBGGItems_UnmatchedGame(t *testing.T) {
	b := newTestBackend(t)
	stubHTTP(t, func(*http.Request) (int, string) { return 0, "" })
	item := BGGItem{ObjectID: "1", Name: "Abyss"}
	item.Status.Wishlist = "1"

	rebuild, err := b.processBGGItems([]BGGItem{item})

	if err != nil {
		t.Errorf("got %v, want no error", err)
	}
	if !rebuild {
		t.Error("want a rebuild for the new game")
	}
}

func TestRunJobs_RecordsFailures(t *testing.T) {
	b, _ := newAlertBackend(t)
	b.countryCode = ""

	b.runJobs()

	state := syncState(t, b)
	if got := state.GetInt("failed_runs"); got != 1 {
		t.Errorf("failed_runs = %d, want 1", got)
	}
	assertContains(t, state.GetString("last_error"), "username", "country code")
}

// stubSync serves $80 history and a $55 price for g1, and fails for every other game.
func stubSync(t *testing.T) {
	var points []string
	for i := 89; i >= 0; i-- {
		date := time.Now().UTC().AddDate(0, 0, -i).Format("2006-01-02")
		points = append(points, `{"dt":"`+date+`T00:00:00.000Z","min":80}`)
	}
	recent := `{"result":{"data":[` + strings.Join(points, ",") + `]}}`
	prices := `[` + recent + `,{"result":{"data":{"id":"s","latest":{"min":55}}}},{"result":{"data":[]}}]`
	stubHTTP(t, func(r *http.Request) (int, string) {
		switch {
		case !strings.Contains(r.URL.RawQuery, "g1"):
			return 0, ""
		case strings.Contains(r.URL.Path, "price.list"):
			return http.StatusOK, inStock(55)
		default:
			return http.StatusOK, prices
		}
	})
}

func TestSyncBGOPrices_ReportsFailedAlert(t *testing.T) {
	b, box := newAlertBackend(t)
	box.err = errors.New("smtp down")
	addItem(t, b, "g1", map[string]any{"price": 80})
	stubSync(t)

	if _, err := b.syncBGOPrices(); err == nil || !strings.Contains(err.Error(), "smtp down") {
		t.Errorf("got %v, want the email error", err)
	}
}

// One of three games gets a price back: the sync reports a failure but still uses that price.
func TestSyncBGOPrices_LowCoverage(t *testing.T) {
	b, box := newAlertBackend(t)
	working := addItem(t, b, "g1", map[string]any{"price": 80})
	addItem(t, b, "g2", map[string]any{"price": 80})
	addItem(t, b, "g3", map[string]any{"price": 80})

	stubSync(t)

	rebuild, err := b.syncBGOPrices()

	if err == nil {
		t.Error("want an error when most prices are missing")
	}
	if !rebuild {
		t.Error("want a rebuild for the new price")
	}
	assertSent(t, box, 1)
	assertAlerted(t, b, working, 55)
}
