package sources

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
)

// LectorXDSourceID is the canonical 64-bit Tachiyomi ID for LectorXD (es).
const LectorXDSourceID int64 = 4078570629457850125

func init() {
	Register(LectorXDSourceID, NewLectorXDHandler())
}

type LectorXDHandler struct {
	name    string
	baseURL string
}

func NewLectorXDHandler() *LectorXDHandler {
	return &LectorXDHandler{
		name:    "LectorXD",
		baseURL: "https://lectorxd.com",
	}
}

func (h *LectorXDHandler) Name() string {
	return h.name
}

// GetPopularManga retrieves popular manga from /catalogo?page=X
func (h *LectorXDHandler) GetPopularManga(ctx context.Context, page int) ([]MangaItem, bool, error) {
	if page <= 0 {
		page = 1
	}
	targetURL := fmt.Sprintf("%s/catalogo?page=%d", h.baseURL, page)
	return h.fetchMangaGrid(ctx, targetURL)
}

// GetLatestManga retrieves latest added/updated manga from /agregados-recientemente?page=X
func (h *LectorXDHandler) GetLatestManga(ctx context.Context, page int) ([]MangaItem, bool, error) {
	if page <= 0 {
		page = 1
	}
	targetURL := fmt.Sprintf("%s/agregados-recientemente?page=%d", h.baseURL, page)
	return h.fetchMangaGrid(ctx, targetURL)
}

func (h *LectorXDHandler) fetchMangaGrid(ctx context.Context, targetURL string) ([]MangaItem, bool, error) {
	html, err := FetchHTML(ctx, targetURL, h.baseURL+"/")
	if err != nil {
		return nil, false, err
	}

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return nil, false, err
	}

	var items []MangaItem
	seen := make(map[string]bool)

	doc.Find("article").Each(func(i int, s *goquery.Selection) {
		a := s.Find("a[href]").First()
		href, _ := a.Attr("href")
		if href == "" {
			return
		}

		img := s.Find("img").First()
		title, _ := img.Attr("alt")
		if title == "" {
			title = strings.TrimSpace(s.Find("h3, h2, h4, .title").First().Text())
		}
		if title == "" {
			title = strings.TrimSpace(a.Text())
		}

		thumb, _ := img.Attr("src")
		if thumb == "" {
			thumb, _ = img.Attr("data-src")
		}

		mangaURL := href
		if strings.HasPrefix(mangaURL, h.baseURL) {
			mangaURL = strings.TrimPrefix(mangaURL, h.baseURL)
		}

		if seen[mangaURL] || title == "" {
			return
		}
		seen[mangaURL] = true

		items = append(items, MangaItem{
			Title:        title,
			URL:          mangaURL,
			ThumbnailURL: thumb,
			Status:       1,
			SourceID:     LectorXDSourceID,
		})
	})

	hasNext := len(items) >= 20
	return items, hasNext, nil
}

// SearchManga searches manga online via /api/search?q=...
func (h *LectorXDHandler) SearchManga(ctx context.Context, query string, page int) ([]MangaItem, bool, error) {
	if strings.TrimSpace(query) == "" {
		return h.GetPopularManga(ctx, page)
	}

	searchURL := fmt.Sprintf("%s/api/search?q=%s", h.baseURL, url.QueryEscape(query))
	rawJSON, err := FetchHTML(ctx, searchURL, h.baseURL+"/")
	if err != nil {
		return nil, false, err
	}

	type LectorSearchResult struct {
		Results []struct {
			ID         int    `json:"id"`
			Title      string `json:"title"`
			Slug       string `json:"slug"`
			CoverImage string `json:"coverImage"`
			Type       string `json:"type"`
		} `json:"results"`
	}

	var result LectorSearchResult
	if err := json.Unmarshal([]byte(rawJSON), &result); err != nil {
		return nil, false, fmt.Errorf("parsing LectorXD search response: %w", err)
	}

	var items []MangaItem
	for _, it := range result.Results {
		mType := it.Type
		if mType == "" {
			mType = "manhwa"
		}
		mangaURL := fmt.Sprintf("/%s/%s", mType, it.Slug)
		items = append(items, MangaItem{
			Title:        it.Title,
			URL:          mangaURL,
			ThumbnailURL: it.CoverImage,
			Status:       1,
			SourceID:     LectorXDSourceID,
		})
	}

	return items, false, nil
}

// unwrapAstro recursively unwraps Astro Island typed props [type, value] into clean Go maps and slices.
func unwrapAstro(v any) any {
	switch val := v.(type) {
	case []any:
		if len(val) == 2 {
			if _, ok := val[0].(float64); ok {
				return unwrapAstro(val[1])
			}
		}
		res := make([]any, len(val))
		for i, item := range val {
			res[i] = unwrapAstro(item)
		}
		return res
	case map[string]any:
		res := make(map[string]any, len(val))
		for k, item := range val {
			res[k] = unwrapAstro(item)
		}
		return res
	default:
		return v
	}
}

// GetChapterList retrieves all chapters by extracting Astro Island props or falling back to chaptersList JSON array.
func (h *LectorXDHandler) GetChapterList(ctx context.Context, mangaURL string) ([]ChapterItem, error) {
	targetURL := mangaURL
	if !strings.HasPrefix(targetURL, "http://") && !strings.HasPrefix(targetURL, "https://") {
		targetURL = h.baseURL + "/" + strings.TrimLeft(mangaURL, "/")
	}

	htmlContent, err := FetchHTML(ctx, targetURL, h.baseURL+"/")
	if err != nil {
		return nil, err
	}

	// 1. Primary: Extract directly from Astro Island props (used by modern Astro-based LectorXD)
	doc, errDoc := goquery.NewDocumentFromReader(strings.NewReader(htmlContent))
	if errDoc == nil {
		var astroChapters []ChapterItem
		doc.Find("astro-island").Each(func(i int, s *goquery.Selection) {
			if len(astroChapters) > 0 {
				return
			}
			propsAttr, exists := s.Attr("props")
			if !exists || !strings.Contains(propsAttr, "chapters") {
				return
			}
			rawProps := html.UnescapeString(propsAttr)
			var rawData any
			if errUnmarshal := json.Unmarshal([]byte(rawProps), &rawData); errUnmarshal != nil {
				return
			}
			unwrapped, ok := unwrapAstro(rawData).(map[string]any)
			if !ok {
				return
			}
			chListRaw, ok := unwrapped["chapters"].([]any)
			if !ok || len(chListRaw) == 0 {
				return
			}

			mType, _ := unwrapped["mangaType"].(string)
			if mType == "" {
				mType = "manga"
			}
			mSlug, _ := unwrapped["mangaSlug"].(string)
			if mSlug == "" {
				parts := strings.Split(strings.Trim(mangaURL, "/"), "/")
				mSlug = parts[len(parts)-1]
			}

			total := len(chListRaw)
			for idx, item := range chListRaw {
				chMap, ok := item.(map[string]any)
				if !ok {
					continue
				}
				chVal := strings.TrimSpace(fmt.Sprintf("%v", chMap["chapter"]))
				if chVal == "" || chVal == "<nil>" {
					continue
				}
				chNum, _ := strconv.ParseFloat(chVal, 32)
				var groupSuffix string
				if gID, ok := chMap["groupId"]; ok && gID != nil {
					groupSuffix = fmt.Sprintf("?g=%v", gID)
				}
				chURL := fmt.Sprintf("/%s/%s/leer/%s%s", mType, mSlug, chVal, groupSuffix)
				chName := fmt.Sprintf("Capítulo %s", chVal)

				var dateUpload int64
				if pubAt := parseLectorXDDate(chMap["publishAt"]); pubAt > 0 {
					dateUpload = pubAt
				} else if createAt := parseLectorXDDate(chMap["createdAt"]); createAt > 0 {
					dateUpload = createAt
				}

				astroChapters = append(astroChapters, ChapterItem{
					Name:          chName,
					URL:           chURL,
					RealURL:       h.baseURL + chURL,
					ChapterNumber: float32(chNum),
					DateUpload:    dateUpload,
					SourceOrder:   total - idx,
				})
			}
		})

		if len(astroChapters) > 0 {
			return astroChapters, nil
		}
	}

	// 2. Fallback: Extract slug, type, and chaptersList from script tags
	reSlug := regexp.MustCompile(`const\s+(?:mangaSlug|slug)\s*=\s*"([^"]+)"`)
	reType := regexp.MustCompile(`(?:const\s+mangaType\s*=\s*"([^"]+)"|"type"\s*:\s*"([^"]+)")`)
	reList := regexp.MustCompile(`const\s+chaptersList\s*=\s*(\[.*?\]);`)

	mSlugMatch := reSlug.FindStringSubmatch(htmlContent)
	mTypeMatch := reType.FindStringSubmatch(htmlContent)
	mListMatch := reList.FindStringSubmatch(htmlContent)

	chapterDates := make(map[string]int64)

	reAstroProps := regexp.MustCompile(`<astro-island[^>]+props=['"]([^'"]*chapters[^'"]*)['"]`)
	if mProps := reAstroProps.FindStringSubmatch(htmlContent); len(mProps) >= 2 {
		rawProps := html.UnescapeString(mProps[1])
		var props struct {
			Chapters []json.RawMessage `json:"chapters"`
		}
		if err := json.Unmarshal([]byte(rawProps), &props); err == nil && len(props.Chapters) >= 2 {
			var chList [][]json.RawMessage
			if err := json.Unmarshal(props.Chapters[1], &chList); err == nil {
				for _, entry := range chList {
					if len(entry) < 2 {
						continue
					}
					var fields struct {
						Chapter   []json.RawMessage `json:"chapter"`
						Title     []json.RawMessage `json:"title"`
						PublishAt []json.RawMessage `json:"publishAt"`
						CreatedAt []json.RawMessage `json:"createdAt"`
					}
					if err := json.Unmarshal(entry[1], &fields); err != nil {
						continue
					}
					var chRaw, pubRaw, createRaw any
					if len(fields.Chapter) >= 2 {
						_ = json.Unmarshal(fields.Chapter[1], &chRaw)
					}
					if len(fields.PublishAt) >= 2 {
						_ = json.Unmarshal(fields.PublishAt[1], &pubRaw)
					}
					if len(fields.CreatedAt) >= 2 {
						_ = json.Unmarshal(fields.CreatedAt[1], &createRaw)
					}

					chNum := ""
					if chRaw != nil {
						chNum = strings.TrimSpace(fmt.Sprintf("%v", chRaw))
						if chNum == "<nil>" {
							chNum = ""
						}
					}

					var ts int64
					if pubTs := parseLectorXDDate(pubRaw); pubTs > 0 {
						ts = pubTs
					} else if createTs := parseLectorXDDate(createRaw); createTs > 0 {
						ts = createTs
					}
					if chNum != "" && ts > 0 {
						chapterDates[chNum] = ts
						if numF, err := strconv.ParseFloat(chNum, 64); err == nil {
							chapterDates[fmt.Sprintf("%g", numF)] = ts
						}
					}
				}
			}
		}
	}

	if doc, errDoc := goquery.NewDocumentFromReader(strings.NewReader(htmlContent)); errDoc == nil {
		doc.Find("div.group").Each(func(i int, s *goquery.Selection) {
			a := s.Find("a[href*='/leer/']").First()
			href, _ := a.Attr("href")
			if href == "" {
				return
			}
			parts := strings.Split(href, "/leer/")
			if len(parts) < 2 {
				return
			}
			chPart := strings.TrimSpace(strings.Split(parts[1], "?")[0])
			if chPart == "" || chapterDates[chPart] > 0 {
				return
			}

			s.Find("span").Each(func(_ int, span *goquery.Selection) {
				txt := strings.TrimSpace(span.Text())
				if txt == "" || txt == "schedule" || strings.HasPrefix(txt, "Cap") {
					return
				}
				if d := ParseSpanishOrEnglishDate(txt); d > 0 {
					chapterDates[chPart] = d
				} else if d := parseLectorXDRelativeDate(txt); d > 0 {
					chapterDates[chPart] = d
				}
			})
		})
	}

	if len(mListMatch) < 2 {
		// Fallback to scraping a[href*="/leer/"]
		doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlContent))
		if err != nil {
			return nil, fmt.Errorf("parsing HTML for chapters: %w", err)
		}

		var fallbackChapters []ChapterItem
		seen := make(map[string]bool)

		doc.Find("a[href*='/leer/']").Each(func(i int, s *goquery.Selection) {
			href, _ := s.Attr("href")
			if href == "" || seen[href] {
				return
			}
			seen[href] = true

			chURL := href
			if strings.HasPrefix(chURL, h.baseURL) {
				chURL = strings.TrimPrefix(chURL, h.baseURL)
			}

			// Extract chapter number from URL e.g. /manhwa/slug/leer/12
			parts := strings.Split(strings.Trim(chURL, "/"), "/")
			chStr := parts[len(parts)-1]
			num, _ := strconv.ParseFloat(chStr, 32)

			name := strings.TrimSpace(s.Text())
			if name == "" {
				name = fmt.Sprintf("Capítulo %s", chStr)
			}

			dateUp := chapterDates[chStr]
			if dateUp == 0 {
				if numF, err := strconv.ParseFloat(chStr, 64); err == nil {
					dateUp = chapterDates[fmt.Sprintf("%g", numF)]
				}
			}

			fallbackChapters = append(fallbackChapters, ChapterItem{
				Name:          name,
				URL:           chURL,
				RealURL:       h.baseURL + chURL,
				ChapterNumber: float32(num),
				DateUpload:    dateUp,
			})
		})

		total := len(fallbackChapters)
		for i := range fallbackChapters {
			fallbackChapters[i].SourceOrder = total - i
		}

		return fallbackChapters, nil
	}

	mSlug := ""
	if len(mSlugMatch) >= 2 {
		mSlug = mSlugMatch[1]
	} else {
		// Parse from URL
		parts := strings.Split(strings.Trim(mangaURL, "/"), "/")
		mSlug = parts[len(parts)-1]
	}

	mType := ""
	if len(mTypeMatch) >= 2 {
		if mTypeMatch[1] != "" {
			mType = mTypeMatch[1]
		} else if len(mTypeMatch) >= 3 && mTypeMatch[2] != "" {
			mType = mTypeMatch[2]
		}
	}
	if mType == "" {
		parts := strings.Split(strings.Trim(mangaURL, "/"), "/")
		if len(parts) >= 2 {
			mType = parts[0]
		}
		if mType == "" {
			mType = "manhwa"
		}
	}

	type ChapterEntry struct {
		Chapter string      `json:"chapter"`
		GroupID interface{} `json:"groupId"`
	}

	var rawEntries []ChapterEntry
	if err := json.Unmarshal([]byte(mListMatch[1]), &rawEntries); err != nil {
		return nil, fmt.Errorf("decoding chaptersList: %w", err)
	}

	var chapters []ChapterItem
	// Reverse so that newest/highest chapter is index 0 for UI presentation
	total := len(rawEntries)
	for i := total - 1; i >= 0; i-- {
		entry := rawEntries[i]
		chNum, _ := strconv.ParseFloat(entry.Chapter, 32)
		chURL := fmt.Sprintf("/%s/%s/leer/%s", mType, mSlug, entry.Chapter)
		chName := fmt.Sprintf("Capítulo %s", entry.Chapter)

		dateUp := chapterDates[entry.Chapter]
		if dateUp == 0 {
			if numF, err := strconv.ParseFloat(entry.Chapter, 64); err == nil {
				dateUp = chapterDates[fmt.Sprintf("%g", numF)]
			}
		}
		if dateUp == 0 {
			cleanNum := strings.TrimLeft(entry.Chapter, "0")
			for k, v := range chapterDates {
				if strings.TrimLeft(k, "0") == cleanNum {
					dateUp = v
					break
				}
			}
		}

		chapters = append(chapters, ChapterItem{
			Name:          chName,
			URL:           chURL,
			RealURL:       h.baseURL + chURL,
			ChapterNumber: float32(chNum),
			DateUpload:    dateUp,
			SourceOrder:   i + 1,
		})
	}

	return chapters, nil
}

func parseLectorXDDate(val any) int64 {
	if val == nil {
		return 0
	}
	switch v := val.(type) {
	case int64:
		if v > 0 {
			if v < 10000000000 {
				return v * 1000
			}
			return v
		}
	case int:
		if v > 0 {
			iv := int64(v)
			if iv < 10000000000 {
				return iv * 1000
			}
			return iv
		}
	case float64:
		if v > 0 {
			iv := int64(v)
			if iv < 10000000000 {
				return iv * 1000
			}
			return iv
		}
	case string:
		str := strings.TrimSpace(v)
		if str == "" || str == "null" {
			return 0
		}
		if num, err := strconv.ParseInt(str, 10, 64); err == nil && num > 0 {
			if num < 10000000000 {
				return num * 1000
			}
			return num
		}
		for _, layout := range []string{
			time.RFC3339Nano,
			time.RFC3339,
			"2006-01-02T15:04:05.000Z07:00",
			"2006-01-02T15:04:05Z07:00",
			"2006-01-02 15:04:05",
			"2006-01-02",
			"02/01/2006",
			"02-01-2006",
			"02.01.2006",
			"02/01/06",
			"2 Jan 2006",
		} {
			if t, err := time.Parse(layout, str); err == nil {
				if t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0 {
					t = t.Add(12 * time.Hour)
				}
				return t.UnixMilli()
			}
		}
		if rel := parseLectorXDRelativeDate(str); rel > 0 {
			return rel
		}
		if rel := ParseSpanishOrEnglishDate(str); rel > 0 {
			return rel
		}
	}
	return 0
}

func parseLectorXDRelativeDate(dateStr string) int64 {
	dateStr = strings.TrimSpace(strings.ToLower(dateStr))
	if dateStr == "" {
		return 0
	}
	now := time.Now()

	if dateStr == "hoy" || strings.Contains(dateStr, "ahora") {
		return now.UnixMilli()
	}
	if dateStr == "ayer" {
		return now.Add(-24 * time.Hour).UnixMilli()
	}

	re := regexp.MustCompile(`(?i)(?:hace\s+)?(\d+)\s*([a-zA-Záéíóúñ]+)(?:\s+ago)?`)
	m := re.FindStringSubmatch(dateStr)
	if len(m) == 3 {
		n, err := strconv.Atoi(m[1])
		if err == nil && n > 0 {
			unit := m[2]
			switch {
			case strings.HasPrefix(unit, "d"): // d, dia, dias, días, day, days
				return now.Add(-time.Duration(n) * 24 * time.Hour).UnixMilli()
			case strings.HasPrefix(unit, "h"): // h, hora, horas, hour, hours
				return now.Add(-time.Duration(n) * time.Hour).UnixMilli()
			case unit == "mo" || strings.HasPrefix(unit, "mes") || strings.HasPrefix(unit, "mon"): // mo, mes, meses, month, months
				return now.AddDate(0, -n, 0).UnixMilli()
			case strings.HasPrefix(unit, "min") || unit == "m": // m, min, minuto, minutos
				return now.Add(-time.Duration(n) * time.Minute).UnixMilli()
			case strings.HasPrefix(unit, "sem") || strings.HasPrefix(unit, "w"): // sem, semanas, w, week, weeks
				return now.Add(-time.Duration(n) * 7 * 24 * time.Hour).UnixMilli()
			case strings.HasPrefix(unit, "a") || strings.HasPrefix(unit, "y"): // año, anos, a, year, years, y
				return now.AddDate(-n, 0, 0).UnixMilli()
			}
		}
	}

	for _, layout := range []string{"02/01/2006", "2006-01-02", "02-01-2006", "2 Jan 2006", "02/01/06"} {
		if t, err := time.Parse(layout, dateStr); err == nil {
			if t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0 {
				t = t.Add(12 * time.Hour)
			}
			return t.UnixMilli()
		}
	}

	return 0
}

// GetPageList retrieves all page image URLs from a chapter reader page.
func (h *LectorXDHandler) GetPageList(ctx context.Context, chapterURL string, mangaURL string) ([]string, error) {
	targetURL := chapterURL
	if !strings.HasPrefix(targetURL, "http://") && !strings.HasPrefix(targetURL, "https://") {
		targetURL = h.baseURL + "/" + strings.TrimLeft(chapterURL, "/")
	}

	html, err := FetchHTML(ctx, targetURL, h.baseURL+"/")
	if err != nil {
		return nil, err
	}

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return nil, err
	}

	var pages []string
	seen := make(map[string]bool)

	// Primary selector: img.page-image inside #reader-app
	doc.Find("img.page-image, #reader-app img").Each(func(i int, s *goquery.Selection) {
		src, _ := s.Attr("data-src")
		if src == "" {
			src, _ = s.Attr("src")
		}
		if src == "" {
			src, _ = s.Attr("data-original-src")
		}
		if src == "" || seen[src] {
			return
		}
		// Ignore cover thumbnails or small UI assets
		if strings.Contains(src, "/covers/") || strings.Contains(src, "avatar") || strings.HasPrefix(src, "data:") {
			return
		}
		seen[src] = true
		pages = append(pages, src)
	})

	if len(pages) == 0 {
		// Fallback: search regex for cdn URLs in HTML
		reImg := regexp.MustCompile(`https?://[^"'\s]*cdnlxd\.xyz/[^"'\s]+\.webp`)
		matches := reImg.FindAllString(html, -1)
		for _, m := range matches {
			if !strings.Contains(m, "/covers/") && !seen[m] {
				seen[m] = true
				pages = append(pages, m)
			}
		}
	}

	if len(pages) == 0 {
		return nil, fmt.Errorf("no pages found on %s", targetURL)
	}

	return pages, nil
}
