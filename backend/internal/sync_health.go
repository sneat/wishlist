package internal

import (
	"fmt"
	htmltemplate "html/template"
	"strings"
	"time"
)

const (
	failureReminderDays = 7
	// maxStoredError keeps errors within PocketBase's default text limit of 5000 characters.
	maxStoredError     = 1000
	troubleshootingURL = "https://github.com/sneat/wishlist#troubleshooting"
)

// checkPriceCoverage returns an error if fewer than half of the expected prices arrived.
// Single games often fail, so only widespread gaps count.
func checkPriceCoverage(expected, received int) error {
	if received*2 >= expected {
		return nil
	}
	return fmt.Errorf("only got prices for %d of %d games", received, expected)
}

// recordSyncResult counts failed syncs in a row and emails when there are too many.
// A nil syncErr resets the count.
func (b *Backend) recordSyncResult(syncErr error, now time.Time) error {
	record, err := b.alertSettingsRecord()
	if err != nil {
		return err
	}

	if syncErr == nil {
		record.Set("failed_runs", 0)
		record.Set("last_error", "")
		record.Set("failure_sent_at", nil)
		return b.Save(record)
	}

	message := syncErr.Error()
	if runes := []rune(message); len(runes) > maxStoredError {
		message = string(runes[:maxStoredError]) + "…"
	}
	failedRuns := record.GetInt("failed_runs") + 1
	record.Set("failed_runs", failedRuns)
	record.Set("last_error", message)
	if err = b.Save(record); err != nil {
		return err
	}

	s, err := b.loadAlertSettings()
	if err != nil {
		return err
	}
	if !s.Enabled || s.Email == "" || s.FailureRuns == 0 || failedRuns < s.FailureRuns {
		return nil
	}
	lastSent := record.GetDateTime("failure_sent_at").Time()
	if !lastSent.IsZero() && now.Before(lastSent.AddDate(0, 0, failureReminderDays)) {
		return nil
	}

	subject, html, text, err := renderFailureEmail(failedRuns, message)
	if err != nil {
		return fmt.Errorf("failed to render sync failure email: %w", err)
	}
	if err = b.sendEmail(s.Email, subject, html, text); err != nil {
		return fmt.Errorf("failed to send sync failure email: %w", err)
	}

	record.Set("failure_sent_at", now)
	return b.Save(record)
}

var failureHTMLTemplate = htmltemplate.Must(htmltemplate.New("failure").Parse(`<div style="font-family:sans-serif;font-size:15px;line-height:1.5">
<p>{{.Summary}} You may be missing price alerts.</p>
<p style="white-space:pre-line">Latest error: {{.Error}}</p>
<p><a href="{{.URL}}">Troubleshooting</a></p>
</div>
`))

func renderFailureEmail(failedRuns int, message string) (subject, html, text string, err error) {
	times := "times"
	if failedRuns == 1 {
		times = "time"
	}
	subject = fmt.Sprintf("Wishlist sync has failed %d %s in a row", failedRuns, times)

	var body strings.Builder
	if err = failureHTMLTemplate.Execute(&body, map[string]string{
		"Summary": subject + ".",
		"Error":   message,
		"URL":     troubleshootingURL,
	}); err != nil {
		return "", "", "", err
	}

	text = fmt.Sprintf("%s. You may be missing price alerts.\n\nLatest error: %s\n\nTroubleshooting: %s\n",
		subject, message, troubleshootingURL)

	return subject, body.String(), text, nil
}
