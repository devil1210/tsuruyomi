package service

import (
	"fmt"
	"math"
	"sort"
	"time"

	"tsuruyomi/internal/models"
)

const (
	minReleasesRequired   = 3
	maxHistoryDaysToCheck = 10
	hiatusCyclesMultiplier = 4
	maxIntervalDays       = 35
)

// PredictNextChapter estimates the release schedule of a series based on its chapter timestamps
// (inspired by Suwayomi-Tsumiru's NextUpdatePredictor algorithm).
// It returns a human-friendly string (e.g., "Esperado hoy", "Mañana", "En 4 días", "En pausa (Hiatus)")
// or an empty string if there is not enough historical publication data.
func PredictNextChapter(chapters []models.ChapterDataClass, now time.Time) string {
	if len(chapters) < minReleasesRequired {
		return ""
	}

	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	latestPlausibleDay := today.AddDate(0, 0, 1)

	// Helper to extract unique calendar days (UTC) from epoch timestamps (millis or seconds)
	extractDays := func(getter func(ch models.ChapterDataClass) int64, isSeconds bool) []time.Time {
		seen := make(map[string]bool)
		var days []time.Time
		for _, ch := range chapters {
			raw := getter(ch)
			if raw <= 0 {
				continue
			}
			var t time.Time
			if isSeconds {
				t = time.Unix(raw, 0).UTC()
			} else {
				t = time.UnixMilli(raw).UTC()
			}
			day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
			if day.After(latestPlausibleDay) {
				continue
			}
			key := day.Format("2006-01-02")
			if !seen[key] {
				seen[key] = true
				days = append(days, day)
			}
		}
		// Sort descending (newest first)
		sort.Slice(days, func(i, j int) bool {
			return days[i].After(days[j])
		})
		return days
	}

	uploadDays := extractDays(func(ch models.ChapterDataClass) int64 { return ch.UploadDate }, false)
	fetchDays := extractDays(func(ch models.ChapterDataClass) int64 { return ch.FetchedAt }, true)

	var history []time.Time
	if len(uploadDays) >= minReleasesRequired {
		history = uploadDays
	} else if len(fetchDays) >= minReleasesRequired {
		history = fetchDays
	} else {
		return ""
	}

	if len(history) > maxHistoryDaysToCheck {
		history = history[:maxHistoryDaysToCheck]
	}

	// Calculate gaps between consecutive releases
	var gaps []int
	for i := 0; i < len(history)-1; i++ {
		gap := int(math.Round(history[i].Sub(history[i+1]).Hours() / 24))
		if gap > 0 {
			gaps = append(gaps, gap)
		}
	}

	if len(gaps) == 0 {
		return ""
	}

	sort.Ints(gaps)
	medianGap := gaps[len(gaps)/2]
	if medianGap < 1 {
		medianGap = 1
	} else if medianGap > maxIntervalDays {
		medianGap = maxIntervalDays
	}

	anchor := history[0]
	daysSinceLastRelease := int(math.Round(today.Sub(anchor).Hours() / 24))

	// Check for hiatus (4 cycles without release)
	if daysSinceLastRelease > medianGap*hiatusCyclesMultiplier {
		return "En pausa (Hiatus)"
	}

	// Calculate next expected release date
	next := anchor.AddDate(0, 0, medianGap)
	for next.Before(today) {
		next = next.AddDate(0, 0, medianGap)
	}

	daysUntil := int(math.Round(next.Sub(today).Hours() / 24))
	switch {
	case daysUntil <= 0:
		return "Esperado hoy"
	case daysUntil == 1:
		return "Mañana"
	default:
		return fmt.Sprintf("En %d días", daysUntil)
	}
}
