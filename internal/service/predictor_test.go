package service

import (
	"testing"
	"time"

	"tsuruyomi/internal/models"
)

func TestPredictNextChapter(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)

	// Scenario 1: Weekly releases, last release was 4 days ago -> expected in 3 days
	lastRelease := now.AddDate(0, 0, -4)
	rel2 := lastRelease.AddDate(0, 0, -7)
	rel3 := rel2.AddDate(0, 0, -7)
	rel4 := rel3.AddDate(0, 0, -7)

	chaptersWeekly := []models.ChapterDataClass{
		{UploadDate: lastRelease.UnixMilli()},
		{UploadDate: rel2.UnixMilli()},
		{UploadDate: rel3.UnixMilli()},
		{UploadDate: rel4.UnixMilli()},
	}

	res := PredictNextChapter(chaptersWeekly, now)
	if res != "En 3 días" {
		t.Errorf("expected 'En 3 días', got %q", res)
	}

	// Scenario 2: Weekly releases, last release was 6 days ago -> expected tomorrow
	lastRelease6 := now.AddDate(0, 0, -6)
	chaptersTomorrow := []models.ChapterDataClass{
		{UploadDate: lastRelease6.UnixMilli()},
		{UploadDate: lastRelease6.AddDate(0, 0, -7).UnixMilli()},
		{UploadDate: lastRelease6.AddDate(0, 0, -14).UnixMilli()},
	}
	resTomorrow := PredictNextChapter(chaptersTomorrow, now)
	if resTomorrow != "Mañana" {
		t.Errorf("expected 'Mañana', got %q", resTomorrow)
	}

	// Scenario 3: Weekly releases, last release was 7 days ago -> expected today
	lastRelease7 := now.AddDate(0, 0, -7)
	chaptersToday := []models.ChapterDataClass{
		{UploadDate: lastRelease7.UnixMilli()},
		{UploadDate: lastRelease7.AddDate(0, 0, -7).UnixMilli()},
		{UploadDate: lastRelease7.AddDate(0, 0, -14).UnixMilli()},
	}
	resToday := PredictNextChapter(chaptersToday, now)
	if resToday != "Esperado hoy" {
		t.Errorf("expected 'Esperado hoy', got %q", resToday)
	}

	// Scenario 4: Hiatus (last release > medianGap * 4 ago, e.g. 40 days ago for weekly)
	lastReleaseHiatus := now.AddDate(0, 0, -40)
	chaptersHiatus := []models.ChapterDataClass{
		{UploadDate: lastReleaseHiatus.UnixMilli()},
		{UploadDate: lastReleaseHiatus.AddDate(0, 0, -7).UnixMilli()},
		{UploadDate: lastReleaseHiatus.AddDate(0, 0, -14).UnixMilli()},
	}
	resHiatus := PredictNextChapter(chaptersHiatus, now)
	if resHiatus != "En pausa (Hiatus)" {
		t.Errorf("expected 'En pausa (Hiatus)', got %q", resHiatus)
	}

	// Scenario 5: Not enough chapters (< 3)
	chaptersFew := []models.ChapterDataClass{
		{UploadDate: lastRelease.UnixMilli()},
		{UploadDate: rel2.UnixMilli()},
	}
	resFew := PredictNextChapter(chaptersFew, now)
	if resFew != "" {
		t.Errorf("expected empty string for < 3 chapters, got %q", resFew)
	}
}
