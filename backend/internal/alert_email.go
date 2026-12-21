package internal

import (
	"cmp"
	"fmt"
	htmltemplate "html/template"
	"math"
	"net/url"
	"slices"
	"strings"
	texttemplate "text/template"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// priceAlert is a game worth emailing about.
type priceAlert struct {
	// Record is the game's items record.
	Record     *core.Record
	Offer      BGOOffer
	Comparison priceComparison
}

// alertView is a priceAlert formatted for the templates.
type alertView struct {
	Name        string
	Thumbnail   htmltemplate.HTMLAttr
	Price       string
	Store       string
	PercentOff  int
	Median      string
	PreviousLow string
	BuyURL      string
	HistoryURL  string
}

type alertEmailView struct {
	BaselineDays int
	LowMonths    int
	Alerts       []alertView
}

// Mail apps ignore most CSS outside style attributes, hence the table and inline styles.
var alertHTMLTemplate = htmltemplate.Must(htmltemplate.New("html").Parse(`<table role="presentation" cellpadding="0" cellspacing="0" style="font-family:sans-serif;font-size:15px;line-height:1.5">
{{- range .Alerts}}
<tr>
<td width="100" valign="top" style="padding:0 16px 24px 0">
{{- if .Thumbnail}}<img {{.Thumbnail}} alt="{{.Name}}" width="100" style="display:block;width:100px;height:auto">{{end -}}
</td>
<td valign="top" style="padding:0 0 24px">
<strong>{{.Name}}</strong><br>
{{.Price}} at {{.Store}}{{if .PercentOff}} ({{.PercentOff}}% off){{end}}<br>
{{- if .Median}}
Usual price {{.Median}} ({{$.BaselineDays}}-day median)<br>
{{- end}}
{{- if .PreviousLow}}
Previous {{$.LowMonths}}-month low {{.PreviousLow}}<br>
{{- end}}
<a href="{{.BuyURL}}">Buy</a> &nbsp; <a href="{{.HistoryURL}}">Price history</a>
</td>
</tr>
{{- end}}
</table>
`))

var alertTextTemplate = texttemplate.Must(texttemplate.New("text").Parse(`
{{- range .Alerts -}}
{{.Name}}: {{.Price}} at {{.Store}}{{if .PercentOff}} ({{.PercentOff}}% off){{end}}
{{- if .Median}}
  Usual price {{.Median}} ({{$.BaselineDays}}-day median)
{{- end}}
{{- if .PreviousLow}}
  Previous {{$.LowMonths}}-month low {{.PreviousLow}}
{{- end}}
  Buy: {{.BuyURL}}
  Price history: {{.HistoryURL}}

{{end}}`))

// renderAlertEmail builds the digest, with the largest discount first.
func renderAlertEmail(alerts []priceAlert, s alertSettings, countryCode string) (subject, html, text string, err error) {
	sorted := slices.Clone(alerts)
	slices.SortStableFunc(sorted, func(a, b priceAlert) int {
		return cmp.Compare(b.Comparison.percentOff(b.Offer.Price), a.Comparison.percentOff(a.Offer.Price))
	})

	view := alertEmailView{BaselineDays: s.BaselineDays, LowMonths: s.LowMonths}
	for _, alert := range sorted {
		jump := url.Values{"pid": {alert.Offer.ID}, "r": {strings.ToLower(countryCode)}}
		view.Alerts = append(view.Alerts, alertView{
			Name:        alert.Record.GetString("name"),
			Thumbnail:   thumbnailSrc(alert.Record.GetString("thumbnail")),
			Price:       formatPrice(alert.Offer.Price, alert.Offer.Currency),
			Store:       alert.Offer.Store,
			PercentOff:  int(math.Round(alert.Comparison.percentOff(alert.Offer.Price))),
			Median:      formatPrice(alert.Comparison.Median, alert.Offer.Currency),
			PreviousLow: formatPrice(alert.Comparison.PreviousLow, alert.Offer.Currency),
			BuyURL:      "https://jump.boardgameoracle.com/price-search?" + jump.Encode(),
			HistoryURL: fmt.Sprintf("https://www.boardgameoracle.com/en-%s/boardgame/price/%s",
				strings.ToUpper(countryCode), url.PathEscape(alert.Record.GetString("bgo_id"))),
		})
	}

	var htmlBody, textBody strings.Builder
	if err = alertHTMLTemplate.Execute(&htmlBody, view); err != nil {
		return "", "", "", err
	}
	if err = alertTextTemplate.Execute(&textBody, view); err != nil {
		return "", "", "", err
	}

	subject = fmt.Sprintf("%d wishlist price alerts", len(alerts))
	if len(alerts) == 1 {
		subject = "1 wishlist price alert"
	}

	return subject, htmlBody.String(), textBody.String(), nil
}

// thumbnailSrc builds an img src attribute. Templates escape brackets in URLs, which BGG's
// image server rejects, so this only escapes what HTML needs.
func thumbnailSrc(thumbnail string) htmltemplate.HTMLAttr {
	if !strings.HasPrefix(thumbnail, "https://") {
		return ""
	}
	return htmltemplate.HTMLAttr(`src="` + htmltemplate.HTMLEscapeString(thumbnail) + `"`)
}

// formatPrice drops the cents from whole amounts. It returns "" for 0, meaning unknown.
func formatPrice(price float64, currency string) string {
	if price == 0 {
		return ""
	}
	symbol := "$"
	if currency == "GBP" {
		symbol = "£"
	}
	return symbol + strings.TrimSuffix(fmt.Sprintf("%.2f", price), ".00")
}
