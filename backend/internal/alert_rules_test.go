package internal

import (
	"testing"
	"time"
)

var testNow = time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)

func defaultAlertSettings() alertSettings {
	return alertSettings{
		Enabled:           true,
		Email:             "a@example.com",
		DropPercent:       25,
		BaselineDays:      90,
		LowMonths:         6,
		LowMarginPercent:  5,
		MinSaving:         10,
		RepeatDropPercent: 5,
		RepeatDays:        30,
		LowestPriority:    5,
		FailureRuns:       2,
	}
}

// history builds a point every step days, oldest first, ending on testNow's date.
func history(count, step int, priceAt func(daysAgo int) float64) []BGOPricePoint {
	today := testNow.Truncate(24 * time.Hour)
	points := make([]BGOPricePoint, 0, count)
	for i := count - 1; i >= 0; i-- {
		points = append(points, BGOPricePoint{
			Date:     today.AddDate(0, 0, -i*step),
			MinPrice: priceAt(i * step),
		})
	}
	return points
}

func TestComparePrice(t *testing.T) {
	steady := func(price float64) func(int) float64 {
		return func(int) float64 { return price }
	}
	dip := func(daysAgo int) float64 {
		if daysAgo > 115 && daysAgo < 125 {
			return 65
		}
		return 80
	}
	noDrop := func(s *alertSettings) { s.DropPercent = 0 }
	noLow := func(s *alertSettings) { s.LowMonths = 0 }

	for _, tc := range []struct {
		name       string
		price      float64
		priceAt    func(int) float64
		adjust     func(*alertSettings)
		qualifies  bool
		median     float64
		previous   float64
		dailyCount int
		noYear     bool
	}{
		{name: "steady then cheap", price: 55, priceAt: steady(80), qualifies: true, median: 80, previous: 80},
		{name: "exactly 25% below", price: 60, priceAt: steady(80), adjust: noLow, qualifies: true, median: 80},
		{name: "just under 25% below", price: 61, priceAt: steady(80), adjust: noLow, median: 80},
		{name: "trivial saving", price: 1.9, priceAt: steady(2), median: 2, previous: 2},
		{name: "percentage met but saving too small", price: 22, priceAt: steady(30), median: 30, previous: 30},
		{name: "beats an older dip", price: 55, priceAt: dip, adjust: noDrop, qualifies: true, median: 80, previous: 65},
		{name: "beats an older dip by too little", price: 56, priceAt: dip, adjust: noDrop, median: 80, previous: 65},
		{
			name: "sale already in the history", price: 55, qualifies: true, median: 80, previous: 80,
			priceAt: func(d int) float64 {
				if d < 3 {
					return 55
				}
				return 80
			},
		},
		{
			name: "lower price held for months", price: 50, adjust: noLow, median: 50,
			priceAt: func(d int) float64 {
				if d < 80 {
					return 50
				}
				return 80
			},
		},
		{
			name: "previous low has become the usual price", price: 50, median: 50, previous: 80,
			priceAt: func(d int) float64 {
				if d < 100 {
					return 50
				}
				return 80
			},
		},
		{
			name: "was cheaper earlier in the same sale", price: 60, adjust: noDrop, median: 80, previous: 55,
			priceAt: func(d int) float64 {
				switch {
				case d < 5:
					return 60
				case d < 20:
					return 55
				default:
					return 80
				}
			},
		},
		{
			name: "zero prices ignored", price: 55, qualifies: true, median: 80, previous: 80,
			priceAt: func(d int) float64 {
				if d%7 == 0 && d%2 == 1 {
					return 0
				}
				return 80
			},
		},
		{name: "short history", price: 40, priceAt: steady(80), dailyCount: 20, noYear: true},
		{name: "no history", price: 40, priceAt: steady(0)},
		{
			name: "both rules off", price: 10, priceAt: steady(80), median: 80,
			adjust: func(s *alertSettings) { s.DropPercent, s.LowMonths = 0, 0 },
		},
		{
			name: "shortest baseline", price: 60, qualifies: true, median: 80,
			adjust:  func(s *alertSettings) { s.BaselineDays, s.LowMonths = 7, 0 },
			priceAt: steady(80),
		},
		{
			// The daily data would give 60; a year of weekly data gives 80.
			name: "long baseline uses weekly data", price: 60, qualifies: true, median: 80,
			adjust: func(s *alertSettings) { s.BaselineDays, s.LowMonths = 365, 0 },
			priceAt: func(d int) float64 {
				if d < 90 {
					return 60
				}
				return 80
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := defaultAlertSettings()
			if tc.adjust != nil {
				tc.adjust(&s)
			}
			count := 90
			if tc.dailyCount > 0 {
				count = tc.dailyCount
			}
			daily := history(count, 1, tc.priceAt)
			var yearly []BGOPricePoint
			if !tc.noYear {
				yearly = history(52, 7, tc.priceAt)
			}

			got := comparePrice(tc.price, daily, yearly, s, testNow)

			want := priceComparison{Median: tc.median, PreviousLow: tc.previous, Qualifies: tc.qualifies}
			if got != want {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestPercentOff(t *testing.T) {
	for _, tc := range []struct{ median, low, price, want float64 }{
		{80, 0, 60, 25},
		{0, 80, 60, 25},
		{50, 80, 50, 37.5},
		{0, 0, 50, 0},
	} {
		c := priceComparison{Median: tc.median, PreviousLow: tc.low}
		if got := c.percentOff(tc.price); got != tc.want {
			t.Errorf("%+v at %v: got %v, want %v", c, tc.price, got, tc.want)
		}
	}
}

func TestShouldRepeat(t *testing.T) {
	yesterday := testNow.AddDate(0, 0, -1)
	off := func(s *alertSettings) { s.RepeatDropPercent, s.RepeatDays = 0, 0 }

	for _, tc := range []struct {
		name   string
		price  float64
		sent   time.Time
		adjust func(*alertSettings)
		want   bool
	}{
		{"never sent", 100, time.Time{}, nil, true},
		{"same price", 100, yesterday, nil, false},
		{"fell too little", 91, yesterday, nil, false},
		{"fell enough", 90, yesterday, nil, true},
		{"29 days later", 100, testNow.AddDate(0, 0, -29), nil, false},
		{"30 days later", 100, testNow.AddDate(0, 0, -30), nil, true},
		{"repeats off", 10, testNow.AddDate(0, 0, -90), off, false},
		{"repeats off, never sent", 100, time.Time{}, off, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := defaultAlertSettings()
			if tc.adjust != nil {
				tc.adjust(&s)
			}
			if got := shouldRepeat(tc.price, 100, tc.sent, s, testNow); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPassesFilters(t *testing.T) {
	for _, tc := range []struct {
		price, maxPrice  float64
		priority, lowest int
		want             bool
	}{
		{51, 50, 3, 5, false},
		{50, 50, 3, 5, true},
		{5000, 0, 3, 5, true},
		{50, 0, 3, 2, false},
		{50, 0, 2, 2, true},
		{50, 0, 0, 2, true},
	} {
		s := defaultAlertSettings()
		s.MaxPrice, s.LowestPriority = tc.maxPrice, tc.lowest
		if got := passesFilters(tc.price, tc.priority, s); got != tc.want {
			t.Errorf("%+v: got %v", tc, got)
		}
	}
}
