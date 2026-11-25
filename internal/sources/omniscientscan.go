package sources

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// OmniscientScanSourceID is the canonical 64-bit Tachiyomi source ID for Omniscient Scan (es).
const OmniscientScanSourceID int64 = 8770470826842748123

func init() {
	Register(OmniscientScanSourceID, NewOmniscientScanHandler())
}

type OmniscientScanHandler struct {
	name    string
	baseURL string
}

func NewOmniscientScanHandler() *OmniscientScanHandler {
	return &OmniscientScanHandler{
		name:    "Omniscient Scan",
		baseURL: "https://omniscan.site",
	}
}

func (h *OmniscientScanHandler) Name() string {
	return h.name
}

// normalizeText removes diacritics and converts text to lower case for search matching.
func normalizeText(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	res, _, _ := transform.String(t, s)
	return strings.ToLower(strings.TrimSpace(res))
}

func (h *OmniscientScanHandler) GetPopularManga(ctx context.Context, page int) ([]MangaItem, bool, error) {
	if page > 1 {
		return nil, false, nil // Omniscient Scan renders all catalog items on single library page
	}

	targetURL := h.baseURL + "/biblioteca"
	html, err := FetchHTML(ctx, targetURL, h.baseURL+"/")
	if err != nil {
		return nil, false, fmt.Errorf("fetching Omniscient Scan library: %w", err)
	}

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return nil, false, fmt.Errorf("parsing HTML: %w", err)
	}

	var items []MangaItem
	doc.Find("article.lbx-card[data-kind=serie], article.lbx-card").Each(func(i int, s *goquery.Selection) {
		link := s.Find(".lbx-info h3 a").First()
		if link.Length() == 0 {
			link = s.Find("a").First()
		}
		href, _ := link.Attr("href")
		title := strings.TrimSpace(link.Text())
		if title == "" {
			title = strings.TrimSpace(s.AttrOr("data-title", ""))
		}
		if href == "" || title == "" {
			return
		}

		img := s.Find(".lbx-cover img").First()
		thumb, _ := img.Attr("src")
		if thumb == "" {
			thumb, _ = img.Attr("data-src")
		}
		if strings.HasPrefix(thumb, "/") {
			thumb = h.baseURL + thumb
		}

		mangaURL := href
		if strings.HasPrefix(mangaURL, h.baseURL) {
			mangaURL = strings.TrimPrefix(mangaURL, h.baseURL)
		}

		statusStr := strings.ToLower(s.AttrOr("data-estado", ""))
		status := 1 // ongoing
		if strings.Contains(statusStr, "end") || strings.Contains(statusStr, "finaliz") {
			status = 2 // completed
		} else if strings.Contains(statusStr, "paus") || strings.Contains(statusStr, "hiatus") {
			status = 6 // hiatus
		}

		genresRaw := s.AttrOr("data-genres", "")
		var genres []string
		if genresRaw != "" {
			parts := strings.Split(genresRaw, "|")
			for _, p := range parts {
				pClean := strings.TrimSpace(p)
				if pClean != "" {
					genres = append(genres, pClean)
				}
			}
		}

		items = append(items, MangaItem{
			Title:        title,
			URL:          mangaURL,
			ThumbnailURL: thumb,
			Status:       status,
			Genres:       genres,
			SourceID:     OmniscientScanSourceID,
		})
	})

	return items, false, nil
}

func (h *OmniscientScanHandler) GetLatestManga(ctx context.Context, page int) ([]MangaItem, bool, error) {
	return h.GetPopularManga(ctx, page)
}

func (h *OmniscientScanHandler) SearchManga(ctx context.Context, query string, page int) ([]MangaItem, bool, error) {
	cleanQuery := strings.TrimSpace(query)
	if cleanQuery == "" {
		return h.GetPopularManga(ctx, page)
	}

	all, _, err := h.GetPopularManga(ctx, 1)
	if err != nil {
		return nil, false, err
	}

	normQuery := normalizeText(cleanQuery)
	var filtered []MangaItem
	for _, it := range all {
		if strings.Contains(normalizeText(it.Title), normQuery) {
			filtered = append(filtered, it)
		}
	}

	return filtered, false, nil
}

func (h *OmniscientScanHandler) GetMangaDetails(ctx context.Context, mangaURL string) (*MangaItem, error) {
	fullURL := mangaURL
	if !strings.HasPrefix(fullURL, "http://") && !strings.HasPrefix(fullURL, "https://") {
		fullURL = h.baseURL + "/" + strings.TrimLeft(mangaURL, "/")
	}

	htmlContent, err := FetchHTML(ctx, fullURL, h.baseURL+"/")
	if err != nil {
		return nil, fmt.Errorf("fetching Omniscient Scan manga details: %w", err)
	}

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlContent))
	if err != nil {
		return nil, fmt.Errorf("parsing HTML: %w", err)
	}

	title := strings.TrimSpace(doc.Find("h1.fx-title").First().Text())
	thumb, _ := doc.Find(".fx-cover img.cover, .fx-cover img").First().Attr("src")
	if strings.HasPrefix(thumb, "/") {
		thumb = h.baseURL + thumb
	}

	desc := strings.TrimSpace(doc.Find("#fxSynText, .fx-syn-text, .fx-syn").First().Text())

	var genres []string
	doc.Find(".fx-dl div:has(dt:contains(Género)) dd, .fx-dl div:has(dt:contains(Genero)) dd, .fx-genres a").Each(func(i int, s *goquery.Selection) {
		t := strings.TrimSpace(s.Text())
		if t != "" {
			parts := strings.Split(t, ",")
			for _, p := range parts {
				pClean := strings.TrimSpace(p)
				if pClean != "" {
					genres = append(genres, pClean)
				}
			}
		}
	})

	author := strings.TrimSpace(doc.Find(".fx-dl div:has(dt:contains(Autor)) dd").First().Text())
	artist := strings.TrimSpace(doc.Find(".fx-dl div:has(dt:contains(Artista)) dd").First().Text())

	status := 1
	statusText := strings.ToLower(doc.Find(".fx-dl div:has(dt:contains(Estado)) .ok, .fx-dl div:has(dt:contains(Estado)) dd").First().Text())
	if strings.Contains(statusText, "end") || strings.Contains(statusText, "finaliz") || strings.Contains(statusText, "complet") {
		status = 2
	} else if strings.Contains(statusText, "paus") || strings.Contains(statusText, "hiatus") {
		status = 6
	}

	cleanURL := mangaURL
	if strings.HasPrefix(cleanURL, h.baseURL) {
		cleanURL = strings.TrimPrefix(cleanURL, h.baseURL)
	}

	return &MangaItem{
		Title:        title,
		ThumbnailURL: thumb,
		Description:  desc,
		Author:       author,
		Artist:       artist,
		Status:       status,
		Genres:       genres,
		URL:          cleanURL,
		SourceID:     OmniscientScanSourceID,
	}, nil
}

func (h *OmniscientScanHandler) GetChapterList(ctx context.Context, mangaURL string) ([]ChapterItem, error) {
	fullURL := mangaURL
	if !strings.HasPrefix(fullURL, "http://") && !strings.HasPrefix(fullURL, "https://") {
		fullURL = h.baseURL + "/" + strings.TrimLeft(mangaURL, "/")
	}

	htmlContent, err := FetchHTML(ctx, fullURL, h.baseURL+"/")
	if err != nil {
		return nil, fmt.Errorf("fetching Omniscient Scan chapter list: %w", err)
	}

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlContent))
	if err != nil {
		return nil, fmt.Errorf("parsing HTML: %w", err)
	}

	var chapters []ChapterItem
	doc.Find("#chapterList a.chapter").Each(func(i int, s *goquery.Selection) {
		href, exists := s.Attr("href")
		if !exists || href == "" {
			return
		}

		cleanURL := href
		if strings.HasPrefix(cleanURL, h.baseURL) {
			cleanURL = strings.TrimPrefix(cleanURL, h.baseURL)
		}

		chName := strings.TrimSpace(s.Find(".chapter-copy strong").First().Text())
		if chName == "" {
			chName = strings.TrimSpace(s.Text())
		}
		if s.HasClass("is-locked") {
			chName = "🔒 " + chName
		}

		var chNum float32
		if dataNum, ok := s.Attr("data-number"); ok && dataNum != "" {
			if parsed, errNum := strconv.ParseFloat(dataNum, 32); errNum == nil {
				chNum = float32(parsed)
			}
		}
		if chNum == 0 {
			chNum = ParseChapterNumber(chName)
		}

		dateStr := strings.TrimSpace(s.Find(".chapter-date").First().AttrOr("title", ""))
		if dateStr == "" {
			dateStr = strings.TrimSpace(s.Find(".chapter-date").First().Text())
		}
		dateUpload := ParseSpanishOrEnglishDate(dateStr)

		scanlator := strings.TrimSpace(s.Find(".chapter-by").First().Text())
		scanlator = strings.TrimPrefix(scanlator, "◈")
		scanlator = strings.TrimSpace(scanlator)

		chapters = append(chapters, ChapterItem{
			Name:          chName,
			URL:           cleanURL,
			RealURL:       h.baseURL + cleanURL,
			ChapterNumber: chNum,
			DateUpload:    dateUpload,
			Scanlator:     scanlator,
		})
	})

	total := len(chapters)
	for i := range chapters {
		chapters[i].SourceOrder = total - i
	}

	return chapters, nil
}

func (h *OmniscientScanHandler) GetPageList(ctx context.Context, chapterURL string, mangaURL string) ([]string, error) {
	fullURL := chapterURL
	if !strings.HasPrefix(fullURL, "http://") && !strings.HasPrefix(fullURL, "https://") {
		fullURL = h.baseURL + "/" + strings.TrimLeft(chapterURL, "/")
	}

	htmlContent, err := FetchHTML(ctx, fullURL, h.baseURL+"/")
	if err != nil {
		return nil, fmt.Errorf("fetching chapter page: %w", err)
	}

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlContent))
	if err != nil {
		return nil, fmt.Errorf("parsing HTML: %w", err)
	}

	var pages []string
	doc.Find("#readerImages img").Each(func(i int, s *goquery.Selection) {
		src, exists := s.Attr("src")
		if !exists || src == "" {
			src, exists = s.Attr("data-file")
		}
		if exists && src != "" {
			cleanSrc := strings.TrimSpace(src)
			if strings.HasPrefix(cleanSrc, "/") {
				cleanSrc = h.baseURL + cleanSrc
			}
			pages = append(pages, cleanSrc)
		}
	})

	if len(pages) == 0 {
		return nil, fmt.Errorf("no pages found in Omniscient Scan chapter %s", fullURL)
	}

	return pages, nil
}
