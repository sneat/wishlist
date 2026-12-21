package internal

import (
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/mailer"
)

// alertSettingsRecord returns the single alert_settings record.
func (b *Backend) alertSettingsRecord() (*core.Record, error) {
	record, err := b.FindFirstRecordByFilter("alert_settings", "id != ''")
	if err != nil {
		return nil, fmt.Errorf("failed to load the alert_settings record: %w", err)
	}
	return record, nil
}

// loadAlertSettings reads the settings from PocketBase and applies the ALERT_EMAIL override.
func (b *Backend) loadAlertSettings() (alertSettings, error) {
	record, err := b.alertSettingsRecord()
	if err != nil {
		return alertSettings{}, err
	}

	s := alertSettings{
		Email:             record.GetString("email"),
		Enabled:           record.GetBool("enabled"),
		DropPercent:       record.GetFloat("drop_percent"),
		BaselineDays:      record.GetInt("baseline_days"),
		LowMonths:         record.GetInt("low_months"),
		LowMarginPercent:  record.GetFloat("low_margin_percent"),
		MinSaving:         record.GetFloat("min_saving"),
		RepeatDropPercent: record.GetFloat("repeat_drop_percent"),
		RepeatDays:        record.GetInt("repeat_days"),
		MaxPrice:          record.GetFloat("max_price"),
		LowestPriority:    record.GetInt("lowest_priority"),
		FailureRuns:       record.GetInt("failure_runs"),
	}

	switch override := strings.TrimSpace(b.alertEmail); {
	case strings.EqualFold(override, "off"):
		s.Enabled = false
	case override != "":
		address, err := mail.ParseAddress(override)
		if err != nil {
			return alertSettings{}, fmt.Errorf("ALERT_EMAIL is neither an email address nor \"off\": %w", err)
		}
		s.Email = address.Address
	}

	return s, nil
}

// sendPriceAlerts emails a digest of games that have become unusually cheap.
func (b *Backend) sendPriceAlerts(prices []*BGOPriceData, now time.Time) error {
	s, err := b.loadAlertSettings()
	if err != nil {
		return err
	}
	if !s.Enabled || s.Email == "" {
		return nil
	}

	alerts, err := b.findPriceAlerts(prices, s, now)
	if err != nil || len(alerts) == 0 {
		return err
	}

	subject, html, text, err := renderAlertEmail(alerts, s, b.countryCode)
	if err != nil {
		return fmt.Errorf("failed to render price alert email: %w", err)
	}
	if err = b.sendEmail(s.Email, subject, html, text); err != nil {
		return fmt.Errorf("failed to send price alert email: %w", err)
	}
	b.Logger().With("count", len(alerts)).Info("Sent price alert email")

	for _, alert := range alerts {
		alert.Record.Set("alert_price", alert.Offer.Price)
		alert.Record.Set("alerted_at", now)
		if err := b.Save(alert.Record); err != nil {
			b.Logger().
				With("name", alert.Record.GetString("name")).
				Error("Failed to record price alert, so it may be sent again", "error", err)
		}
	}

	return nil
}

// findPriceAlerts returns the games to alert about, each with its cheapest in-stock offer.
// It only fails if no offers could be fetched at all.
func (b *Backend) findPriceAlerts(prices []*BGOPriceData, s alertSettings, now time.Time) ([]priceAlert, error) {
	records, err := b.FindRecordsByFilter(
		"items",
		"bgo_id != '' && is_owned = false && deleted = false",
		"",
		0,
		0,
	)
	if err != nil {
		return nil, err
	}

	pricesByID := make(map[string]*BGOPriceData, len(prices))
	for _, data := range prices {
		pricesByID[data.PriceSummary.BgoId] = data
	}

	var (
		alerts   []priceAlert
		failures []error
		attempts int
	)
	for _, record := range records {
		data := pricesByID[record.GetString("bgo_id")]
		if data == nil {
			continue
		}

		check := func(price float64) (priceComparison, bool) {
			if price <= 0 ||
				!passesFilters(price, record.GetInt("priority"), s) ||
				!shouldRepeat(price, record.GetFloat("alert_price"), record.GetDateTime("alerted_at").Time(), s, now) {
				return priceComparison{}, false
			}
			comparison := comparePrice(price, data.History, data.YearHistory, s, now)
			return comparison, comparison.Qualifies
		}

		price := data.PriceSummary.Latest.Min
		if price > 0 && !record.GetDateTime("alerted_at").IsZero() &&
			saleEnded(price, record.GetFloat("alert_price"), s) &&
			!comparePrice(price, data.History, data.YearHistory, s, now).Qualifies {
			// Forget the alert so that the next sale is emailed straight away.
			record.Set("alert_price", 0)
			record.Set("alerted_at", nil)
			if err := b.Save(record); err != nil {
				return nil, fmt.Errorf("failed to clear price alert: %w", err)
			}
			continue
		}

		if _, ok := check(price); !ok {
			continue
		}

		attempts++
		offer, err := b.fetchCheapestOffer(record.GetString("bgo_id"))
		if err != nil {
			b.Logger().
				With("name", record.GetString("name")).
				Error("Failed to fetch store offers", "error", err)
			failures = append(failures, err)
			continue
		}
		if offer == nil {
			continue
		}

		// The summary price can be out of date, so check what stores are charging.
		if comparison, ok := check(offer.Price); ok {
			alerts = append(alerts, priceAlert{Record: record, Offer: *offer, Comparison: comparison})
		}
	}

	if attempts > 0 && len(failures) == attempts {
		return nil, fmt.Errorf("failed to fetch any store offers: %w", errors.Join(failures...))
	}

	return alerts, nil
}

// emailTimeout is a variable so that tests can shorten it.
var emailTimeout = 60 * time.Second

func (b *Backend) sendEmail(to, subject, html, text string) error {
	// Without SMTP, PocketBase uses the local sendmail, which can accept mail and never deliver it.
	if !b.Settings().SMTP.Enabled {
		return errors.New("SMTP is not turned on in PocketBase's mail settings")
	}

	meta := b.Settings().Meta
	message := &mailer.Message{
		From:    mail.Address{Name: meta.SenderName, Address: meta.SenderAddress},
		To:      []mail.Address{{Address: to}},
		Subject: subject,
		HTML:    html,
		Text:    text,
	}

	// PocketBase's mail client has no timeout, so a stalled server would block every later sync.
	sent := make(chan error, 1)
	go func() { sent <- b.NewMailClient().Send(message) }()
	select {
	case err := <-sent:
		return err
	case <-time.After(emailTimeout):
		return fmt.Errorf("mail server didn't respond within %s", emailTimeout)
	}
}
