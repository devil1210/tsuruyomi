package sources

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLectorXDParsing(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/catalogo":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`
				<html>
				<body>
					<article>
						<a href="/manhwa/solo-leveling">
							<img src="https://s1.cdnlxd.xyz/covers/solo.webp" alt="Solo Leveling" />
						</a>
					</article>
				</body>
				</html>
			`))

		case r.URL.Path == "/api/search":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{
				"results": [
					{
						"id": 6910,
						"title": "Solo Leveling",
						"slug": "comic-solo-leveling",
						"coverImage": "https://s1.cdnlxd.xyz/covers/solo.webp",
						"type": "manhwa"
					}
				]
			}`))

		case r.URL.Path == "/manhwa/comic-solo-leveling":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`
				<html>
				<head>
					<script>
					const mangaSlug = "comic-solo-leveling";
					const mangaType = "manhwa";
					const chaptersList = [{"chapter":"1"},{"chapter":"2"}];
					</script>
				</head>
				<body></body>
				</html>
			`))

		case r.URL.Path == "/manhwa/comic-solo-leveling/leer/2":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`
				<html>
				<body>
					<div id="reader-app">
						<img class="page-image" data-src="https://s1.cdnlxd.xyz/6910/2/1.webp" />
						<img class="page-image" data-src="https://s1.cdnlxd.xyz/6910/2/2.webp" />
					</div>
				</body>
				</html>
			`))

		default:
			http.NotFound(w, r)
		}
	}))
	defer mockServer.Close()

	h := &LectorXDHandler{
		name:    "LectorXD",
		baseURL: mockServer.URL,
	}

	ctx := context.Background()

	// 1. Test Popular
	items, _, err := h.GetPopularManga(ctx, 1)
	if err != nil {
		t.Fatalf("GetPopularManga failed: %v", err)
	}
	if len(items) != 1 || items[0].Title != "Solo Leveling" {
		t.Errorf("Unexpected popular items: %+v", items)
	}

	// 2. Test Search
	searchItems, _, err := h.SearchManga(ctx, "solo", 1)
	if err != nil {
		t.Fatalf("SearchManga failed: %v", err)
	}
	if len(searchItems) != 1 || searchItems[0].URL != "/manhwa/comic-solo-leveling" {
		t.Errorf("Unexpected search items: %+v", searchItems)
	}

	// 3. Test Chapters
	chapters, err := h.GetChapterList(ctx, "/manhwa/comic-solo-leveling")
	if err != nil {
		t.Fatalf("GetChapterList failed: %v", err)
	}
	if len(chapters) != 2 || chapters[0].ChapterNumber != 2.0 {
		t.Errorf("Unexpected chapters: %+v", chapters)
	}

	// 4. Test Pages
	pages, err := h.GetPageList(ctx, "/manhwa/comic-solo-leveling/leer/2", "/manhwa/comic-solo-leveling")
	if err != nil {
		t.Fatalf("GetPageList failed: %v", err)
	}
	if len(pages) != 2 || pages[0] != "https://s1.cdnlxd.xyz/6910/2/1.webp" {
		t.Errorf("Unexpected pages: %+v", pages)
	}
}

func TestParseLectorXDRelativeDate(t *testing.T) {
	d18 := parseLectorXDRelativeDate("18d")
	if d18 == 0 {
		t.Errorf("Expected non-zero timestamp for 18d")
	}
	d8 := parseLectorXDRelativeDate("8d")
	if d8 == 0 {
		t.Errorf("Expected non-zero timestamp for 8d")
	}
	if d18 >= d8 {
		t.Errorf("Expected 18d to be older (smaller timestamp) than 8d: %d vs %d", d18, d8)
	}
	dHoy := parseLectorXDRelativeDate("hoy")
	if dHoy <= d8 {
		t.Errorf("Expected hoy to be newer than 8d")
	}

	d1mo := parseLectorXDRelativeDate("1mo")
	if d1mo == 0 {
		t.Errorf("Expected non-zero timestamp for 1mo")
	}
	if d1mo >= d18 {
		t.Errorf("Expected 1mo to be older than 18d: %d vs %d", d1mo, d18)
	}

	d1y := parseLectorXDRelativeDate("1y")
	if d1y == 0 {
		t.Errorf("Expected non-zero timestamp for 1y")
	}
	if d1y >= d1mo {
		t.Errorf("Expected 1y to be older than 1mo: %d vs %d", d1y, d1mo)
	}
}

func TestLectorXDAstroIslandParsing(t *testing.T) {
	mockHTML := `
	<html>
	<head>
		<script>
		const mangaSlug = "test-slug";
		const mangaType = "manga";
		const chaptersList = [{"chapter":"70"},{"chapter":"70.1"}];
		</script>
	</head>
	<body>
		<astro-island uid="test-uid" component-url="/_astro/Chapters.js" props="{&quot;chapters&quot;:[1,[[0,{&quot;chapter&quot;:[0,&quot;70.1&quot;],&quot;publishAt&quot;:[0,&quot;2026-10-09T00:00:00.000Z&quot;],&quot;createdAt&quot;:[0,&quot;2026-10-12T18:04:54.628Z&quot;]}],[0,{&quot;chapter&quot;:[0,&quot;70&quot;],&quot;publishAt&quot;:[0,&quot;2025-10-09T00:00:00.000Z&quot;],&quot;createdAt&quot;:[0,&quot;2025-10-12T18:04:54.628Z&quot;]}]]]}"></astro-island>
	</body>
	</html>
	`
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(mockHTML))
	}))
	defer mockServer.Close()

	h := &LectorXDHandler{
		name:    "LectorXD",
		baseURL: mockServer.URL,
	}

	chapters, err := h.GetChapterList(context.Background(), "/manga/test-slug")
	if err != nil {
		t.Fatalf("GetChapterList failed: %v", err)
	}
	if len(chapters) != 2 {
		t.Fatalf("Expected 2 chapters, got %d", len(chapters))
	}
	if chapters[0].DateUpload == 0 {
		t.Errorf("Chapter 70.1 should have DateUpload parsed from Astro island props")
	}
	if chapters[1].DateUpload == 0 {
		t.Errorf("Chapter 70 should have DateUpload parsed from Astro island props")
	}
	if chapters[0].DateUpload <= chapters[1].DateUpload {
		t.Errorf("Chapter 70.1 should be newer than 70")
	}
}
