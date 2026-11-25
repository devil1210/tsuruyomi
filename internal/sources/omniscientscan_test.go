package sources

import (
	"context"
	"testing"
	"time"
)

func TestOmniscientScanPopular(t *testing.T) {
	handler := NewOmniscientScanHandler()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	items, _, err := handler.GetPopularManga(ctx, 1)
	if err != nil {
		t.Fatalf("GetPopularManga failed: %v", err)
	}

	if len(items) == 0 {
		t.Fatalf("GetPopularManga returned 0 items")
	}

	t.Logf("Found %d items in Omniscient Scan catalog. First: %s (%s)", len(items), items[0].Title, items[0].URL)

	// Test details and chapters on first manga
	details, err := handler.GetMangaDetails(ctx, items[0].URL)
	if err != nil {
		t.Fatalf("GetMangaDetails failed: %v", err)
	}
	t.Logf("Manga details: Title=%q, Status=%d, Genres=%v", details.Title, details.Status, details.Genres)

	chapters, err := handler.GetChapterList(ctx, items[0].URL)
	if err != nil {
		t.Fatalf("GetChapterList failed: %v", err)
	}
	t.Logf("Found %d chapters for %s. First: %s (ch=%g, date=%d)", len(chapters), details.Title, chapters[0].Name, chapters[0].ChapterNumber, chapters[0].DateUpload)

	if len(chapters) > 0 {
		pages, err := handler.GetPageList(ctx, chapters[0].URL, items[0].URL)
		if err != nil {
			t.Fatalf("GetPageList failed: %v", err)
		}
		t.Logf("Found %d pages in chapter %s", len(pages), chapters[0].Name)
	}
}
