package sources

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestParseSpanishOrEnglishDate(t *testing.T) {
	tests := []struct {
		input    string
		expected string // YYYY-MM-DD
	}{
		{"03 Nov 2026", "2026-11-03"},
		{"27 Oct 2026", "2026-10-27"},
		{"14 Oct 2026", "2026-10-14"},
		{"20 Jun 2026", "2026-06-20"},
		{"15 Ago 2026", "2026-08-15"},
		{"10 Dic 2026", "2026-12-10"},
		{"05 Ene 2026", "2026-01-05"},
		{"12 Feb 2026", "2026-02-12"},
		{"18 Mar 2026", "2026-03-18"},
		{"22 Abr 2026", "2026-04-22"},
		{"01 May 2026", "2026-05-01"},
		{"08 Jul 2026", "2026-07-08"},
		{"30 Sep 2026", "2026-09-30"},
		{"30 Set 2026", "2026-09-30"},
		{"14 de octubre de 2026", "2026-10-14"},
		{"November 3, 2026", "2026-11-03"},
		{"17 Dec. 2025", "2025-12-17"},
		{"17 Dec 2025", "2025-12-17"},
		{"🕒 17 Dec. 2025", "2025-12-17"},
		{"08/11/2026", "2026-11-08"},
		{"08/11/26", "2026-11-08"},
		{"08.11.2026", "2026-11-08"},
		{"08.11.26", "2026-11-08"},
	}

	for _, tc := range tests {
		ts := ParseSpanishOrEnglishDate(tc.input)
		if ts == 0 {
			t.Errorf("ParseSpanishOrEnglishDate(%q) returned 0, expected %s", tc.input, tc.expected)
			continue
		}
		parsed := time.UnixMilli(ts).UTC().Format("2006-01-02")
		if parsed != tc.expected {
			t.Errorf("ParseSpanishOrEnglishDate(%q) = %s, expected %s", tc.input, parsed, tc.expected)
		}
		// Check that in UTC-3 (America/Santiago) the calendar day does not shift backwards
		chileDate := time.UnixMilli(ts).In(time.FixedZone("CLT", -3*3600)).Format("2006-01-02")
		if chileDate != tc.expected {
			t.Errorf("ParseSpanishOrEnglishDate(%q) in UTC-3 shifted to %s, expected %s", tc.input, chileDate, tc.expected)
		}
	}

	// Test relative dates
	relTests := []string{"1mo", "2mo", "1y", "2d", "5h", "30m", "hace 2 días", "hace un día", "hace una semana", "hace un mes", "hace una hora", "3 weeks ago", "hoy", "ayer", "ahora", "recién"}
	for _, rel := range relTests {
		ts := ParseSpanishOrEnglishDate(rel)
		if ts <= 0 {
			t.Errorf("ParseSpanishOrEnglishDate(%q) failed to parse relative date, returned %d", rel, ts)
		}
	}
}

func TestLeerManhwasChapterParsing(t *testing.T) {
	mockHTML := `
	<html>
	<body>
		<ul class="chapter-list">
			<li class="myfut">
				<a class="leermos" href="/manhwa/test-manga/capitulo-35/" title="Test Manga - Capítulo 35">
					<span class="chapter-name">Capítulo 35</span>
					<span class="ct-update">03 Nov 2026</span>
				</a>
			</li>
			<li class="myfut">
				<a class="leermos" href="/manhwa/test-manga/capitulo-36/" title="Test Manga - Capítulo 36">
					<span class="chapter-name">Capítulo 36</span>
					<span class="ct-update">
						<img src="/images/new.gif" alt="NEW"/>
					</span>
				</a>
			</li>
		</ul>
	</body>
	</html>
	`

	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(mockHTML))
	}))
	defer mockServer.Close()

	handler := NewMadaraHandlerWithPath("LeerManhwas", mockServer.URL, "leer-manhwa-18")
	chapters, err := handler.GetChapterList(context.Background(), "/manhwa/test-manga")
	if err != nil {
		t.Fatalf("GetChapterList failed: %v", err)
	}

	if len(chapters) != 2 {
		t.Fatalf("expected 2 chapters, got %d", len(chapters))
	}

	// First chapter in HTML is Capítulo 35 with "03 Nov 2026"
	ch35 := chapters[0]
	if ch35.Name != "Capítulo 35" {
		t.Errorf("expected name 'Capítulo 35', got %q", ch35.Name)
	}
	if ch35.DateUpload == 0 {
		t.Errorf("ch35 DateUpload should not be 0")
	}
	parsedDate := time.UnixMilli(ch35.DateUpload).UTC().Format("2006-01-02")
	if parsedDate != "2026-11-03" {
		t.Errorf("expected parsedDate '2026-11-03', got %q", parsedDate)
	}

	// Second chapter in HTML is Capítulo 36 with "NEW" image
	ch36 := chapters[1]
	if ch36.Name != "Capítulo 36" {
		t.Errorf("expected name 'Capítulo 36', got %q", ch36.Name)
	}
	if ch36.DateUpload == 0 {
		t.Errorf("ch36 DateUpload should not be 0 for NEW chapter")
	}
	// Difference between now and ch36.DateUpload should be less than 5 seconds
	if time.Since(time.UnixMilli(ch36.DateUpload)) > 5*time.Second {
		t.Errorf("ch36 DateUpload was not assigned current time: %v", ch36.DateUpload)
	}
}

func TestMadaraAlternativeNamesSearch(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			// Standard WordPress search
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`
				<html>
				<body>
					<div class="page-item-detail manga">
						<div class="post-title">
							<a href="/manga/solo-leveling/">Solo Leveling</a>
						</div>
						<div class="item-thumb">
							<img src="/covers/solo.jpg" alt="Solo Leveling" />
						</div>
					</div>
				</body>
				</html>
			`))
		case r.URL.Path == "/wp-admin/admin-ajax.php":
			// Auxiliary search by alternative name
			r.ParseForm()
			if r.FormValue("action") == "madara_load_more" && r.FormValue("vars[meta_query][alternative][value]") != "" {
				w.Header().Set("Content-Type", "text/html")
				w.Write([]byte(`
					<div class="page-item-detail manga">
						<div class="post-title">
							<a href="/manga/only-i-level-up/">Only I Level Up (Alt Title)</a>
						</div>
						<div class="item-thumb">
							<img src="/covers/alt.jpg" alt="Only I Level Up" />
						</div>
					</div>
					<!-- Also test deduplication by repeating the first one -->
					<div class="page-item-detail manga">
						<div class="post-title">
							<a href="/manga/solo-leveling/">Solo Leveling</a>
						</div>
					</div>
				`))
				return
			}
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockServer.Close()

	handler := NewMadaraHandlerWithPath("TestMadara", mockServer.URL, "manga")
	results, hasNext, err := handler.SearchManga(context.Background(), "level up", 1)
	if err != nil {
		t.Fatalf("SearchManga failed: %v", err)
	}
	if hasNext {
		t.Errorf("expected hasNext=false")
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 unique results (1 standard + 1 alt), got %d: %+v", len(results), results)
	}
	if results[0].Title != "Solo Leveling" || results[0].URL != "/manga/solo-leveling/" {
		t.Errorf("unexpected first result: %+v", results[0])
	}
	if results[1].Title != "Only I Level Up (Alt Title)" || results[1].URL != "/manga/only-i-level-up/" {
		t.Errorf("unexpected second result: %+v", results[1])
	}
}

func TestMangasNoSekaiChapterParsing(t *testing.T) {
	mockHTML := `
	<html>
	<head>
		<script id="cfturnstile-js" src="https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit"></script>
	</head>
	<body>
		<div class="grid-capitulos gap-3 my-3">
			<div class="contenedor-capitulo-miniatura gap-4 border-chapter pd-3">
				<div class="col-9 pl-0" style="display: flex;">
					<a href="/manga/test-serie/capitulo-15-2/">
						<img width="100" class="capitulo-miniatura" src="https://imagenes.mangasnosekai.com/thumb.png">
					</a>
					<a href="/manga/test-serie/capitulo-15-2/" class="group flex items-center gap-4 py-1">
						<div class="w-full flex flex-col pl-3 pt-3">
							<div class="text-sm text-gray-200 group-hover:text-white">Capítulo 15.2</div>
							<div class="chapter-text text-xs text-gray-400">
								<time><i>abril 28, 2026</i></time>
							</div>
						</div>
					</a>
				</div>
			</div>
			<div class="contenedor-capitulo-miniatura gap-4 border-chapter pd-3">
				<div class="col-9 pl-0" style="display: flex;">
					<a href="/manga/test-serie/capitulo-15-1/" class="group flex items-center gap-4 py-1">
						<div class="w-full flex flex-col pl-3 pt-3">
							<div class="text-sm text-gray-200 group-hover:text-white">Capítulo 15.1</div>
							<div class="chapter-text text-xs text-gray-400">
								<time><i>abril 21, 2026</i></time>
							</div>
						</div>
					</a>
				</div>
			</div>
		</div>
	</body>
	</html>
	`

	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/manga/test-serie" {
			t.Errorf("unexpected extra request to %s (expected only initial page)", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(mockHTML))
	}))
	defer mockServer.Close()

	handler := NewMadaraHandler("Mangas No Sekai", mockServer.URL)
	chapters, err := handler.GetChapterList(context.Background(), "/manga/test-serie")
	if err != nil {
		t.Fatalf("GetChapterList failed: %v", err)
	}
	if len(chapters) != 2 {
		t.Fatalf("expected 2 chapters, got %d", len(chapters))
	}
	if chapters[0].Name != "Capítulo 15.2" || chapters[0].ChapterNumber != 15.2 {
		t.Errorf("unexpected first chapter: %+v", chapters[0])
	}
	if chapters[0].DateUpload == 0 {
		t.Errorf("expected parsed DateUpload > 0 for 'abril 28, 2026'")
	}
	if chapters[1].Name != "Capítulo 15.1" || chapters[1].ChapterNumber != 15.1 {
		t.Errorf("unexpected second chapter: %+v", chapters[1])
	}
}
