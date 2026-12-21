package internal

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/mailer"
)

func newTestBackend(t *testing.T) *Backend {
	t.Helper()
	b := &Backend{
		PocketBase:  pocketbase.NewWithConfig(pocketbase.Config{DefaultDataDir: t.TempDir()}),
		countryCode: "AU",
	}
	if err := b.Bootstrap(); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	t.Cleanup(func() { _ = b.ResetBootstrapState() })
	if err := b.RunAllMigrations(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return b
}

func TestAlertMigration(t *testing.T) {
	b := newTestBackend(t)

	collection, err := b.FindCollectionByNameOrId("alert_settings")
	if err != nil {
		t.Fatal(err)
	}
	if collection.ListRule != nil || collection.ViewRule != nil || collection.CreateRule != nil ||
		collection.UpdateRule != nil || collection.DeleteRule != nil {
		t.Error("alert_settings must be superuser-only")
	}

	records, err := b.FindAllRecords("alert_settings")
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 {
		t.Fatalf("got %d settings records, want 1", len(records))
	}
	settings := records[0]
	if !settings.GetBool("enabled") {
		t.Error("enabled = false, want true")
	}
	for _, field := range []string{"email", "last_error", "failure_sent_at"} {
		if got := settings.GetString(field); got != "" {
			t.Errorf("%s = %q, want empty", field, got)
		}
	}
	for field, want := range map[string]float64{
		"drop_percent":        25,
		"baseline_days":       90,
		"low_months":          6,
		"low_margin_percent":  5,
		"min_saving":          10,
		"repeat_drop_percent": 5,
		"repeat_days":         30,
		"max_price":           0,
		"lowest_priority":     5,
		"failure_runs":        2,
		"failed_runs":         0,
	} {
		if collection.Fields.GetByName(field) == nil {
			t.Errorf("%s field is missing", field)
		}
		if got := settings.GetFloat(field); got != want {
			t.Errorf("%s = %v, want %v", field, got, want)
		}
	}

	items, err := b.FindCollectionByNameOrId("items")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"alert_price", "alerted_at"} {
		field := items.Fields.GetByName(name)
		if field == nil {
			t.Errorf("items.%s is missing", name)
		} else if !field.GetHidden() {
			t.Errorf("items.%s must be hidden", name)
		}
	}
}

func TestAlertSettingsValidation(t *testing.T) {
	b := newTestBackend(t)

	for _, tc := range []struct {
		field string
		value any
		valid bool
	}{
		{"baseline_days", 7, true},
		{"baseline_days", 365, true},
		{"baseline_days", 6, false},
		{"baseline_days", 0, false},
		{"baseline_days", 366, false},
		{"lowest_priority", 1, true},
		{"lowest_priority", 0, false},
		{"low_months", 0, true},
		{"low_months", 13, false},
		{"drop_percent", 0, true},
		{"drop_percent", 100, false},
		{"min_saving", 2.5, true},
		{"email", "not an email", false},
	} {
		records, err := b.FindAllRecords("alert_settings")
		if err != nil {
			t.Fatal(err)
		}
		records[0].Set(tc.field, tc.value)
		if err := b.Save(records[0]); (err == nil) != tc.valid {
			t.Errorf("%s = %v: error %v, want valid = %v", tc.field, tc.value, err, tc.valid)
		}
	}
}

func updateAlertSettings(t *testing.T, b *Backend, values map[string]any) {
	t.Helper()
	records, err := b.FindAllRecords("alert_settings")
	if err != nil {
		t.Fatal(err)
	}
	records[0].Load(values)
	if err := b.Save(records[0]); err != nil {
		t.Fatal(err)
	}
}

// outbox captures emails instead of sending them. Set err to make sending fail.
type outbox struct {
	messages []*mailer.Message
	err      error
}

func captureEmail(b *Backend) *outbox {
	b.Settings().SMTP.Enabled = true
	box := &outbox{}
	b.OnMailerSend().BindFunc(func(e *core.MailerEvent) error {
		if box.err != nil {
			return box.err
		}
		box.messages = append(box.messages, e.Message)
		return nil
	})
	return box
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func stubHTTP(t *testing.T, respond func(*http.Request) (int, string)) {
	t.Helper()
	original := httpClient.Transport
	t.Cleanup(func() { httpClient.Transport = original })
	httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		status, body := respond(r)
		if status == 0 {
			return nil, errors.New("network down")
		}
		return &http.Response{
			StatusCode: status,
			Status:     http.StatusText(status),
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    r,
		}, nil
	})
}

// stubOffers serves each game's offers by bgo_id, failing for games not listed.
// It returns a count of requests made.
func stubOffers(t *testing.T, offers map[string]string) *int {
	requests := 0
	stubHTTP(t, func(r *http.Request) (int, string) {
		requests++
		input, _ := url.QueryUnescape(r.URL.RawQuery)
		for bgoID, body := range offers {
			if strings.Contains(input, `"key":"`+bgoID+`"`) {
				return http.StatusOK, body
			}
		}
		return http.StatusInternalServerError, ""
	})
	return &requests
}

func addItem(t *testing.T, b *Backend, bgoID string, values map[string]any) *core.Record {
	t.Helper()
	collection, err := b.FindCollectionByNameOrId("items")
	if err != nil {
		t.Fatal(err)
	}
	record := core.NewRecord(collection)
	record.Load(map[string]any{"name": "Game " + bgoID, "bgo_id": bgoID, "bgg_id": bgoID, "priority": 3})
	record.Load(values)
	if err := b.Save(record); err != nil {
		t.Fatal(err)
	}
	return record
}

// priceData is a game that has always been $80 and now costs price.
func priceData(bgoID string, price float64) *BGOPriceData {
	steady := func(int) float64 { return 80 }
	return &BGOPriceData{
		PriceSummary: BGOPriceSummary{ID: "s", BgoId: bgoID, Latest: BGOLatestPrices{Min: price}},
		History:      history(90, 1, steady),
		YearHistory:  history(52, 7, steady),
	}
}

func inStock(price float64) string { return offersBody(offerJSON("o", "in_stock", price)) }

func assertAlerted(t *testing.T, b *Backend, item *core.Record, want float64) {
	t.Helper()
	fresh, err := b.FindRecordById("items", item.Id)
	if err != nil {
		t.Fatal(err)
	}
	if got := fresh.GetFloat("alert_price"); got != want {
		t.Errorf("%s: alert_price = %v, want %v", item.GetString("name"), got, want)
	}
	if got := fresh.GetDateTime("alerted_at"); got.IsZero() != (want == 0) {
		t.Errorf("%s: alerted_at = %q", item.GetString("name"), got)
	}
}

func TestLoadAlertSettings(t *testing.T) {
	for _, tc := range []struct {
		name, override string
		enabled        bool
		wantEnabled    bool
		wantEmail      string
	}{
		{"no override", "", true, true, "a@example.com"},
		{"off", "off", true, false, "a@example.com"},
		{"off, untidy", " OFF ", true, false, "a@example.com"},
		{"address", " b@example.com ", true, true, "b@example.com"},
		{"address, disabled in PocketBase", "b@example.com", false, false, "b@example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newTestBackend(t)
			b.alertEmail = tc.override
			updateAlertSettings(t, b, map[string]any{"enabled": tc.enabled, "email": "a@example.com"})

			got, err := b.loadAlertSettings()
			if err != nil {
				t.Fatal(err)
			}

			want := defaultAlertSettings()
			want.Enabled, want.Email = tc.wantEnabled, tc.wantEmail
			if got != want {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

// newAlertBackend is a test backend with a recipient set and email captured.
func newAlertBackend(t *testing.T) (*Backend, *outbox) {
	b := newTestBackend(t)
	updateAlertSettings(t, b, map[string]any{"email": "a@example.com"})
	return b, captureEmail(b)
}

func assertSent(t *testing.T, box *outbox, want int) {
	t.Helper()
	if got := len(box.messages); got != want {
		t.Fatalf("sent %d emails, want %d", got, want)
	}
}

func TestSendPriceAlerts_SendsOnce(t *testing.T) {
	b, box := newAlertBackend(t)
	stubOffers(t, map[string]string{"g1": inStock(56)})
	item := addItem(t, b, "g1", nil)
	prices := []*BGOPriceData{priceData("g1", 55)}

	if err := b.sendPriceAlerts(prices, testNow); err != nil {
		t.Fatal(err)
	}
	assertSent(t, box, 1)
	if got := box.messages[0].To[0].Address; got != "a@example.com" {
		t.Errorf("sent to %q", got)
	}
	assertContains(t, box.messages[0].HTML, "Game g1", "$56 at Store o")
	assertContains(t, box.messages[0].Text, "Game g1", "$56 at Store o")
	assertAlerted(t, b, item, 56)

	if err := b.sendPriceAlerts(prices, testNow.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	assertSent(t, box, 1)
}

func TestSendPriceAlerts_SkipsWithoutOfferRequests(t *testing.T) {
	for _, tc := range []struct {
		name     string
		item     map[string]any
		settings map[string]any
		price    float64
	}{
		{"owned", map[string]any{"is_owned": true}, nil, 55},
		{"deleted", map[string]any{"deleted": true}, nil, 55},
		{"not cheap", nil, nil, 78},
		{"no price", nil, nil, 0},
		{"over the maximum price", nil, map[string]any{"max_price": 50}, 55},
		{"no recipient", nil, map[string]any{"email": ""}, 55},
		{"disabled", nil, map[string]any{"enabled": false}, 55},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, box := newAlertBackend(t)
			requests := stubOffers(t, map[string]string{"g1": inStock(55)})
			updateAlertSettings(t, b, tc.settings)
			item := addItem(t, b, "g1", tc.item)

			if err := b.sendPriceAlerts([]*BGOPriceData{priceData("g1", tc.price)}, testNow); err != nil {
				t.Fatal(err)
			}

			assertSent(t, box, 0)
			assertAlerted(t, b, item, 0)
			if *requests != 0 {
				t.Errorf("made %d offer requests, want 0", *requests)
			}
		})
	}
}

func TestSendPriceAlerts_RetriesAfterFailedSend(t *testing.T) {
	b, box := newAlertBackend(t)
	stubOffers(t, map[string]string{"g1": inStock(55)})
	item := addItem(t, b, "g1", nil)
	prices := []*BGOPriceData{priceData("g1", 55)}

	box.err = errors.New("smtp down")
	if err := b.sendPriceAlerts(prices, testNow); err == nil {
		t.Error("want an error when sending fails")
	}
	assertAlerted(t, b, item, 0)

	box.err = nil
	if err := b.sendPriceAlerts(prices, testNow.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	assertSent(t, box, 1)
	assertAlerted(t, b, item, 55)
}

func TestSendPriceAlerts_RechecksInStockPrice(t *testing.T) {
	for name, offers := range map[string]string{
		"dearer": offersBody(offerJSON("a", "out_of_stock", 55), offerJSON("b", "in_stock", 78)),
		"none":   offersBody(offerJSON("a", "out_of_stock", 55)),
	} {
		t.Run(name, func(t *testing.T) {
			b, box := newAlertBackend(t)
			stubOffers(t, map[string]string{"g1": offers})
			item := addItem(t, b, "g1", nil)

			if err := b.sendPriceAlerts([]*BGOPriceData{priceData("g1", 55)}, testNow); err != nil {
				t.Fatal(err)
			}

			assertSent(t, box, 0)
			assertAlerted(t, b, item, 0)
		})
	}
}

func TestSendPriceAlerts_OfferRequestFailures(t *testing.T) {
	b, box := newAlertBackend(t)
	working := addItem(t, b, "g1", nil)
	failing := addItem(t, b, "g2", nil)
	prices := []*BGOPriceData{priceData("g1", 55), priceData("g2", 55)}

	stubOffers(t, nil)
	if err := b.sendPriceAlerts(prices, testNow); err == nil {
		t.Error("want an error when every offer request fails")
	}
	assertSent(t, box, 0)

	stubOffers(t, map[string]string{"g1": inStock(55)})
	if err := b.sendPriceAlerts(prices, testNow); err != nil {
		t.Fatal(err)
	}
	assertSent(t, box, 1)
	assertOmits(t, box.messages[0].Text, "Game g2")
	assertAlerted(t, b, working, 55)
	assertAlerted(t, b, failing, 0)
}

// Without SMTP, PocketBase hands mail to the local sendmail, which can accept it and never deliver.
func TestSendPriceAlerts_RequiresSMTP(t *testing.T) {
	b, box := newAlertBackend(t)
	b.Settings().SMTP.Enabled = false
	stubOffers(t, map[string]string{"g1": inStock(55)})
	item := addItem(t, b, "g1", nil)

	if err := b.sendPriceAlerts([]*BGOPriceData{priceData("g1", 55)}, testNow); err == nil {
		t.Error("want an error when SMTP is off")
	}
	assertSent(t, box, 0)
	assertAlerted(t, b, item, 0)
}

func TestSendPriceAlerts_AlertsForNewSale(t *testing.T) {
	b, box := newAlertBackend(t)
	updateAlertSettings(t, b, map[string]any{"low_months": 0})
	stubOffers(t, map[string]string{"g1": inStock(55)})
	item := addItem(t, b, "g1", nil)
	send := func(price float64, day int) {
		t.Helper()
		if err := b.sendPriceAlerts([]*BGOPriceData{priceData("g1", price)}, testNow.AddDate(0, 0, day)); err != nil {
			t.Fatal(err)
		}
	}

	send(55, 0)
	assertSent(t, box, 1)

	// Just above the threshold isn't the end of the sale, so prices can wobble.
	send(61, 1)
	send(55, 2)
	assertSent(t, box, 1)

	send(80, 3)
	assertAlerted(t, b, item, 0)
	send(55, 4)
	assertSent(t, box, 2)
}

func TestSendEmail_TimesOut(t *testing.T) {
	b := newTestBackend(t)
	b.Settings().SMTP.Enabled = true
	original := emailTimeout
	emailTimeout = 20 * time.Millisecond
	release := make(chan struct{})
	done := make(chan struct{})
	b.OnMailerSend().BindFunc(func(*core.MailerEvent) error {
		defer close(done)
		<-release
		return nil
	})
	t.Cleanup(func() {
		close(release)
		<-done
		emailTimeout = original
	})

	if err := b.sendEmail("a@example.com", "Hi", "<p>Hi</p>", "Hi"); err == nil {
		t.Error("want an error when the mail server stalls")
	}
}
