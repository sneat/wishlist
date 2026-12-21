package internal

import (
	"strings"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

func testAlert(name, thumbnail string, offer BGOOffer, comparison priceComparison) priceAlert {
	record := core.NewRecord(core.NewBaseCollection("items"))
	record.SetRaw("name", name)
	record.SetRaw("thumbnail", thumbnail)
	record.SetRaw("bgo_id", "bgo-"+offer.ID)
	return priceAlert{Record: record, Offer: offer, Comparison: comparison}
}

func assertContains(t *testing.T, body string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in:\n%s", want, body)
		}
	}
}

func assertOmits(t *testing.T, body string, unwanted ...string) {
	t.Helper()
	for _, s := range unwanted {
		if strings.Contains(body, s) {
			t.Errorf("unexpected %q in:\n%s", s, body)
		}
	}
}

func TestRenderAlertEmail(t *testing.T) {
	alerts := []priceAlert{
		testAlert("Abyss", "https://example.com/abyss.jpg",
			BGOOffer{ID: "o1", Store: "Gamerholic", Currency: "AUD", Price: 58},
			priceComparison{Median: 81, PreviousLow: 65}),
		testAlert("Azul", "",
			BGOOffer{ID: "o2", Store: "Advent Games", Currency: "AUD", Price: 58.5},
			priceComparison{Median: 97.5}),
	}

	subject, html, text, err := renderAlertEmail(alerts, defaultAlertSettings(), "AU")
	if err != nil {
		t.Fatal(err)
	}

	if subject != "2 wishlist price alerts" {
		t.Errorf("subject = %q", subject)
	}
	for _, body := range []string{html, text} {
		assertContains(t, body,
			"$58 at Gamerholic (28% off)",
			"Usual price $81 (90-day median)",
			"Previous 6-month low $65",
			"$58.50 at Advent Games (40% off)",
			"Usual price $97.50 (90-day median)",
			"https://www.boardgameoracle.com/en-AU/boardgame/price/bgo-o1",
		)
		if strings.Index(body, "Azul") > strings.Index(body, "Abyss") {
			t.Error("the bigger discount should come first")
		}
		if got := strings.Count(body, "Previous 6-month low"); got != 1 {
			t.Errorf("previous low shown %d times, want 1", got)
		}
	}
	assertContains(t, text, "https://jump.boardgameoracle.com/price-search?pid=o1&r=au")
	assertContains(t, html,
		"https://jump.boardgameoracle.com/price-search?pid=o1&amp;r=au",
		`src="https://example.com/abyss.jpg"`,
		`alt="Abyss"`,
	)
	if got := strings.Count(html, "<img"); got != 1 {
		t.Errorf("got %d images, want 1", got)
	}
}

func TestRenderAlertEmail_Thumbnails(t *testing.T) {
	for _, tc := range []struct{ name, thumbnail, want string }{
		// BGG's image server rejects links with escaped brackets.
		{"brackets kept", "https://cf.geekdo-images.com/a=/filters:strip_icc()/pic1.jpg",
			`src="https://cf.geekdo-images.com/a=/filters:strip_icc()/pic1.jpg"`},
		{"quotes escaped", `https://example.com/"><b>.jpg`, `src="https://example.com/&#34;&gt;&lt;b&gt;.jpg"`},
		{"not a web link", "javascript:alert(1)", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			alert := testAlert("Abyss", tc.thumbnail, BGOOffer{ID: "o1", Price: 58}, priceComparison{Median: 81})

			_, html, _, err := renderAlertEmail([]priceAlert{alert}, defaultAlertSettings(), "AU")
			if err != nil {
				t.Fatal(err)
			}

			if tc.want == "" {
				assertOmits(t, html, "<img", "javascript")
			} else {
				assertContains(t, html, tc.want)
			}
		})
	}
}

func TestRenderAlertEmail_SingleAlert(t *testing.T) {
	alert := testAlert("<b>x</b>", "",
		BGOOffer{ID: "o1", Store: "A & B", Currency: "GBP", Price: 58},
		priceComparison{PreviousLow: 80})

	subject, html, text, err := renderAlertEmail([]priceAlert{alert}, defaultAlertSettings(), "GB")
	if err != nil {
		t.Fatal(err)
	}

	if subject != "1 wishlist price alert" {
		t.Errorf("subject = %q", subject)
	}
	assertContains(t, html, "&lt;b&gt;x&lt;/b&gt;", "£58 at A &amp; B")
	assertOmits(t, html, "<b>x</b>", "Usual price")
	assertContains(t, text, "<b>x</b>", "£58 at A & B")
	assertOmits(t, text, "Usual price")
}
