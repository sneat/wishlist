package internal

import (
	"slices"
	"time"
)

const (
	// priceTolerance absorbs float error when comparing prices.
	priceTolerance = 0.005
	// dailyHistoryDays is how far back BGOPriceData.History goes.
	dailyHistoryDays = 90
	// minHistoryPoints and historySlack decide whether history covers a window.
	minHistoryPoints = 5
	historySlack     = 14 * 24 * time.Hour
)

// alertSettings controls which price drops are emailed. See the README for each setting.
type alertSettings struct {
	Email             string
	Enabled           bool
	DropPercent       float64
	BaselineDays      int
	LowMonths         int
	LowMarginPercent  float64
	MinSaving         float64
	RepeatDropPercent float64
	RepeatDays        int
	MaxPrice          float64
	LowestPriority    int
	FailureRuns       int
}

// priceComparison is how a price compares with its history.
// Median and PreviousLow are 0 when there isn't enough history.
type priceComparison struct {
	Median      float64
	PreviousLow float64
	Qualifies   bool
}

// comparePrice checks a price against the drop and low rules.
func comparePrice(price float64, daily, yearly []BGOPricePoint, s alertSettings, now time.Time) priceComparison {
	daily, yearly = cleanHistory(daily), cleanHistory(yearly)

	// Mixing daily and weekly points would give recent months more weight in the median.
	baseline := daily
	if s.BaselineDays > dailyHistoryDays {
		baseline = yearly
	}

	c := priceComparison{
		Median: medianPrice(historySince(baseline, now.AddDate(0, 0, -s.BaselineDays))),
	}
	if s.LowMonths > 0 {
		window := historySince(joinHistory(yearly, daily), now.AddDate(0, -s.LowMonths, 0))
		c.PreviousLow = lowestBeforeSale(window, price)
	}

	dropped := s.DropPercent > 0 && isCheaper(price, c.Median, s.DropPercent, s.MinSaving)
	// A low that has lasted long enough to become the median is the usual price, not a sale.
	newLow := isCheaper(price, c.PreviousLow, s.LowMarginPercent, s.MinSaving) &&
		(c.Median == 0 || price < c.Median-priceTolerance)
	c.Qualifies = dropped || newLow

	return c
}

// percentOff is the discount from the median, or from the previous low if the
// median isn't above the price.
func (c priceComparison) percentOff(price float64) float64 {
	reference := c.Median
	if reference <= price {
		reference = c.PreviousLow
	}
	if reference <= price {
		return 0
	}
	return (reference - price) / reference * 100
}

// shouldRepeat reports whether a game may be alerted, given when and at what price it last was.
func shouldRepeat(price, lastPrice float64, lastSent time.Time, s alertSettings, now time.Time) bool {
	if lastSent.IsZero() {
		return true
	}
	if s.RepeatDropPercent > 0 && isCheaper(price, lastPrice, s.RepeatDropPercent, s.MinSaving) {
		return true
	}
	return s.RepeatDays > 0 && !now.Before(lastSent.AddDate(0, 0, s.RepeatDays))
}

// saleEnded reports whether the price has risen enough since the last alert that a later
// drop is a new sale. The rise must match the repeat rule, so small wobbles don't count.
func saleEnded(price, lastPrice float64, s alertSettings) bool {
	return isCheaper(lastPrice, price, s.RepeatDropPercent, s.MinSaving)
}

func passesFilters(price float64, priority int, s alertSettings) bool {
	return (s.MaxPrice == 0 || price <= s.MaxPrice) && priority <= s.LowestPriority
}

// isCheaper reports whether price is below reference by both the percentage and the amount.
func isCheaper(price, reference, percent, amount float64) bool {
	return price < reference &&
		price <= reference*(1-percent/100)+priceTolerance &&
		reference-price >= amount-priceTolerance
}

// cleanHistory sorts by date and drops days with no price.
func cleanHistory(points []BGOPricePoint) []BGOPricePoint {
	cleaned := make([]BGOPricePoint, 0, len(points))
	for _, p := range points {
		if p.MinPrice > 0 {
			cleaned = append(cleaned, p)
		}
	}
	slices.SortFunc(cleaned, func(a, b BGOPricePoint) int { return a.Date.Compare(b.Date) })
	return cleaned
}

// joinHistory puts the weekly points from before the daily ones in front of them.
func joinHistory(yearly, daily []BGOPricePoint) []BGOPricePoint {
	if len(daily) == 0 {
		return yearly
	}
	end := slices.IndexFunc(yearly, func(p BGOPricePoint) bool { return !p.Date.Before(daily[0].Date) })
	if end == -1 {
		end = len(yearly)
	}
	return slices.Concat(yearly[:end], daily)
}

// historySince returns the points from start onwards, or nil if they don't cover the window.
func historySince(points []BGOPricePoint, start time.Time) []BGOPricePoint {
	first := slices.IndexFunc(points, func(p BGOPricePoint) bool { return !p.Date.Before(start) })
	if first == -1 {
		return nil
	}
	window := points[first:]
	if len(window) < minHistoryPoints || window[0].Date.After(start.Add(historySlack)) {
		return nil
	}
	return window
}

func medianPrice(points []BGOPricePoint) float64 {
	if len(points) == 0 {
		return 0
	}
	prices := make([]float64, len(points))
	for i, p := range points {
		prices[i] = p.MinPrice
	}
	slices.Sort(prices)
	mid := len(prices) / 2
	if len(prices)%2 == 0 {
		return (prices[mid-1] + prices[mid]) / 2
	}
	return prices[mid]
}

// lowestBeforeSale returns the lowest price before the current sale, which is the
// unbroken run of latest points at or below price. If the sale itself was cheaper earlier,
// it returns that instead. It returns 0 if nothing came before.
func lowestBeforeSale(points []BGOPricePoint, price float64) float64 {
	end := len(points)
	for end > 0 && points[end-1].MinPrice <= price+priceTolerance {
		end--
	}
	for _, p := range points[end:] {
		if p.MinPrice < price-priceTolerance {
			end = len(points)
			break
		}
	}
	lowest := 0.0
	for _, p := range points[:end] {
		if lowest == 0 || p.MinPrice < lowest {
			lowest = p.MinPrice
		}
	}
	return lowest
}
