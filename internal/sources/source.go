package sources

import (
	"bytes"
	"context"
	"regexp"
	"strconv"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/proxy"

	"tsuruyomi/internal/config"
	"tsuruyomi/internal/database"
	"tsuruyomi/internal/util"
)

var AppConfig *config.Config

// SetConfig stores the configuration for source operations.
func SetConfig(cfg *config.Config) {
	AppConfig = cfg
}

// DefaultClient is an optimized HTTP client for source scraping with realistic browser headers.
var DefaultClient = &http.Client{
	Timeout: 25 * time.Second,
	Transport: &http.Transport{
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 20,
		IdleConnTimeout:     90 * time.Second,
	},
}

// ConfigureProxy inspects database settings for SOCKS5 proxy configuration and updates DefaultClient transport.
func ConfigureProxy(ctx context.Context) {
	settings, err := database.GetAllServerSettings(ctx)
	if err != nil || settings == nil {
		return
	}

	enabled := settings["socksProxyEnabled"] == "true"
	host := strings.TrimSpace(settings["socksProxyHost"])
	port := strings.TrimSpace(settings["socksProxyPort"])
	user := strings.TrimSpace(settings["socksProxyUsername"])
	pass := strings.TrimSpace(settings["socksProxyPassword"])

	baseTransport := &http.Transport{
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 20,
		IdleConnTimeout:     90 * time.Second,
	}

	if !enabled || host == "" || port == "" {
		DefaultClient.Transport = baseTransport
		return
	}

	addr := fmt.Sprintf("%s:%s", host, port)
	var auth *proxy.Auth
	if user != "" || pass != "" {
		auth = &proxy.Auth{
			User:     user,
			Password: pass,
		}
	}

	dialer, dialErr := proxy.SOCKS5("tcp", addr, auth, proxy.Direct)
	if dialErr != nil {
		log.Printf("[PROXY] Failed to create SOCKS5 dialer for %s: %v", addr, dialErr)
		DefaultClient.Transport = baseTransport
		return
	}

	baseTransport.Dial = dialer.Dial
	DefaultClient.Transport = baseTransport
	log.Printf("[PROXY] Configured SOCKS5 proxy at %s", addr)
}

// ChapterItem represents a chapter's metadata scraped from a source.
type ChapterItem struct {
	Name          string
	URL           string
	RealURL       string
	ChapterNumber float32
	Scanlator     string
	DateUpload    int64
	SourceOrder   int
}

// MangaItem represents a manga's metadata scraped from a source for catalog browsing or searching.
type MangaItem struct {
	ID           string
	Title        string
	Description  string
	Status       int // 1: ongoing, 2: completed, 5: cancelled, 6: hiatus
	ThumbnailURL string
	URL          string
	SourceID     int64
	Genres       []string
	Author       string
	Artist       string
}

// MangaDetailsFetcher can be implemented by sources that support refreshing detailed metadata.
type MangaDetailsFetcher interface {
	GetMangaDetails(ctx context.Context, mangaURL string) (*MangaItem, error)
}

// MangaSearcher is an optional interface for sources that support searching manga online.
type MangaSearcher interface {
	SearchManga(ctx context.Context, query string, page int) ([]MangaItem, bool, error)
}

// PopularLister is an optional interface for sources that support listing popular manga online.
type PopularLister interface {
	GetPopularManga(ctx context.Context, page int) ([]MangaItem, bool, error)
}

// LatestLister is an optional interface for sources that support listing latest updated manga online.
type LatestLister interface {
	GetLatestManga(ctx context.Context, page int) ([]MangaItem, bool, error)
}

// ChapterLister is an optional interface implemented by SourceHandlers that support fetching chapter lists natively in Go.
type ChapterLister interface {
	GetChapterList(ctx context.Context, mangaURL string) ([]ChapterItem, error)
}

// SourceHandler interface for extracting manga and chapter data from a source.
type SourceHandler interface {
	Name() string
	GetPageList(ctx context.Context, chapterURL string, mangaURL string) ([]string, error)
}

var reChapterNum = regexp.MustCompile(`(?i)(?:cap[ií]tulo|chapter|cap|ch|episode|episodio|ep)\s*\.?\s*([0-9]+(?:\.[0-9]+)?)`)
var reGenericNum = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)`)

// ParseChapterNumber extracts a floating-point chapter number from chapter name or string.
func ParseChapterNumber(name string) float32 {
	if m := reChapterNum.FindStringSubmatch(name); len(m) > 1 {
		if f, err := strconv.ParseFloat(m[1], 32); err == nil {
			return float32(f)
		}
	}
	if m := reGenericNum.FindStringSubmatch(name); len(m) > 1 {
		if f, err := strconv.ParseFloat(m[1], 32); err == nil {
			return float32(f)
		}
	}
	return 0
}

var (
	registryMu sync.RWMutex
	registry   = make(map[int64]SourceHandler)
	allNative  = make(map[int64]SourceHandler)
)

// Register associates a source ID with its native Go handler.
func Register(sourceID int64, handler SourceHandler) {
	registryMu.Lock()
	defer registryMu.Unlock()
	registry[sourceID] = handler
	allNative[sourceID] = handler
}

// Unregister removes a source ID from the active registry.
func Unregister(sourceID int64) {
	registryMu.Lock()
	defer registryMu.Unlock()
	delete(registry, sourceID)
}

// RestoreNative restores a compiled native source handler to the active registry if it was previously registered.
func RestoreNative(sourceID int64) bool {
	registryMu.Lock()
	defer registryMu.Unlock()
	if h, ok := allNative[sourceID]; ok {
		registry[sourceID] = h
		return true
	}
	return false
}

// Get returns the native Go handler for a given source ID if one exists.
func Get(sourceID int64) (SourceHandler, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	h, ok := registry[sourceID]
	return h, ok
}

// Has returns true if a native Go handler is registered for sourceID.
func Has(sourceID int64) bool {
	registryMu.RLock()
	defer registryMu.RUnlock()
	_, ok := registry[sourceID]
	return ok
}

// FetchHTML retrieves the body of a URL with desktop browser headers.
func FetchHTML(ctx context.Context, targetURL string, referer string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return "", err
	}

	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/133.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8")
	req.Header.Set("Accept-Language", "es-419,es;q=0.9,en;q=0.8")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}

	domain := util.ExtractDomain(targetURL)
	usedSession := false
	if domain != "" && AppConfig != nil && AppConfig.FlareSolverr.Enabled {
		if cookies, ua, ok := util.GetSession(domain); ok && len(cookies) > 0 {
			usedSession = true
			for _, c := range cookies {
				req.AddCookie(&http.Cookie{
					Name:   c.Name,
					Value:  c.Value,
					Domain: c.Domain,
					Path:   c.Path,
				})
			}
			if ua != "" {
				req.Header.Set("User-Agent", ua)
			}
		}
	}

	resp, err := DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	bodyStr := string(body)

	isChallenge := resp.StatusCode == http.StatusForbidden ||
		resp.StatusCode == http.StatusServiceUnavailable ||
		(resp.StatusCode == http.StatusOK && (
			strings.Contains(bodyStr, "Just a moment...") ||
			strings.Contains(bodyStr, "challenges.cloudflare.com") ||
			strings.Contains(bodyStr, "_cf_chl_opt") ||
			strings.Contains(bodyStr, "cf-browser-verification") ||
			strings.Contains(bodyStr, "challenge-running")))

	if isChallenge && AppConfig != nil && AppConfig.FlareSolverr.Enabled {
		log.Printf("[SOURCES] Cloudflare challenge encountered for %s (HTTP %d). Requesting FlareSolverr bypass...", targetURL, resp.StatusCode)
		if domain != "" && usedSession {
			util.InvalidateSession(domain)
		}
		html, solveErr := util.SolveAndFetchHTML(ctx, AppConfig, targetURL, referer)
		if solveErr == nil && len(html) > 0 {
			return html, nil
		}
		log.Printf("[SOURCES] FlareSolverr challenge bypass warning: %v", solveErr)
	}

	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("HTTP error %d fetching %s", resp.StatusCode, targetURL)
	}

	return bodyStr, nil
}

// FetchHTMLPost performs an HTTP POST request with desktop browser headers and active Cloudflare session cookies.
func FetchHTMLPost(ctx context.Context, targetURL string, referer string, contentType string, body io.Reader) (string, error) {
	var bodyBytes []byte
	if body != nil {
		var err error
		bodyBytes, err = io.ReadAll(body)
		if err != nil {
			return "", err
		}
	}

	domain := util.ExtractDomain(targetURL)

	doPost := func(cookies []util.FlareSolverrCookie, ua string) (*http.Response, string, error) {
		var r io.Reader
		if bodyBytes != nil {
			r = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, r)
		if err != nil {
			return nil, "", err
		}

		if ua != "" {
			req.Header.Set("User-Agent", ua)
		} else {
			req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/133.0.0.0 Safari/537.36")
		}
		req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
		req.Header.Set("Accept-Language", "es-419,es;q=0.9,en;q=0.8")
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		if referer != "" {
			req.Header.Set("Referer", referer)
		}

		for _, c := range cookies {
			if c.Name == "" {
				continue
			}
			req.AddCookie(&http.Cookie{
				Name:   c.Name,
				Value:  c.Value,
				Domain: c.Domain,
				Path:   c.Path,
			})
		}

		resp, err := DefaultClient.Do(req)
		if err != nil {
			return nil, "", err
		}
		defer resp.Body.Close()

		data, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, "", err
		}
		return resp, string(data), nil
	}

	var currentCookies []util.FlareSolverrCookie
	var currentUA string
	usedSession := false
	if domain != "" && AppConfig != nil && AppConfig.FlareSolverr.Enabled {
		if c, ua, ok := util.GetSession(domain); ok && len(c) > 0 {
			currentCookies = c
			currentUA = ua
			usedSession = true
		}
	}

	resp, respBody, err := doPost(currentCookies, currentUA)
	if err != nil {
		return "", err
	}

	isChallenge := resp.StatusCode == http.StatusForbidden ||
		resp.StatusCode == http.StatusServiceUnavailable ||
		(resp.StatusCode == http.StatusOK && (
			strings.Contains(respBody, "Just a moment...") ||
			strings.Contains(respBody, "challenges.cloudflare.com") ||
			strings.Contains(respBody, "_cf_chl_opt") ||
			strings.Contains(respBody, "cf-browser-verification") ||
			strings.Contains(respBody, "challenge-running")))

	if isChallenge && AppConfig != nil && AppConfig.FlareSolverr.Enabled {
		log.Printf("[SOURCES] Cloudflare challenge encountered on POST for %s (HTTP %d). Ensuring session...", targetURL, resp.StatusCode)
		if domain != "" && usedSession {
			util.InvalidateSession(domain)
		}
		ref := referer
		if ref == "" && domain != "" {
			ref = "https://" + domain + "/"
		}
		newCookies, newUA, solveErr := util.EnsureSession(ctx, AppConfig, ref)
		if solveErr == nil && len(newCookies) > 0 {
			retryResp, retryBody, retryErr := doPost(newCookies, newUA)
			if retryErr == nil && retryResp.StatusCode < 400 && !strings.Contains(retryBody, "Just a moment...") {
				return retryBody, nil
			}
		}
	}

	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("HTTP error %d fetching %s", resp.StatusCode, targetURL)
	}

	return respBody, nil
}

// FetchAndSaveChapterPages extracts pages natively in Go and persists them to the PostgreSQL database.
func FetchAndSaveChapterPages(ctx context.Context, sourceID int64, mangaID int, chapterID int64, chapterIndex int, chapterURL string, mangaURL string) ([]string, error) {
	handler, ok := Get(sourceID)
	if !ok {
		return nil, fmt.Errorf("no native Go handler registered for source ID %d", sourceID)
	}

	log.Printf("[SOURCES] Fetching pages for chapter %d (manga %d) via native handler %q...", chapterID, mangaID, handler.Name())
	imageURLs, err := handler.GetPageList(ctx, chapterURL, mangaURL)
	if err != nil {
		if database.DB != nil {
			log.Printf("[SOURCES] Primary handler %s failed for chapter %d (%v). Attempting smart source fallback...", handler.Name(), chapterID, err)
			fallbackPages, fbErr := tryFallbackFetch(ctx, mangaID, chapterID, chapterIndex)
			if fbErr == nil && len(fallbackPages) > 0 {
				return fallbackPages, nil
			}
			log.Printf("[SOURCES] Fallback failed for chapter %d: %v", chapterID, fbErr)
		}
		return nil, fmt.Errorf("handler %s failed: %w", handler.Name(), err)
	}

	if len(imageURLs) == 0 {
		if database.DB != nil {
			log.Printf("[SOURCES] Primary handler %s returned 0 pages for chapter %d. Attempting smart source fallback...", handler.Name(), chapterID)
			fallbackPages, fbErr := tryFallbackFetch(ctx, mangaID, chapterID, chapterIndex)
			if fbErr == nil && len(fallbackPages) > 0 {
				return fallbackPages, nil
			}
		}
		return nil, fmt.Errorf("handler %s returned 0 pages for chapter %d", handler.Name(), chapterID)
	}

	return savePagesForChapter(ctx, mangaID, chapterID, chapterIndex, imageURLs)
}

func savePagesForChapter(ctx context.Context, mangaID int, chapterID int64, chapterIndex int, imageURLs []string) ([]string, error) {
	// Persist to suwayomi.page in PostgreSQL
	if database.DB != nil {
		tx, err := database.DB.Begin(ctx)
		if err == nil {
			// Clear existing pages for this chapter
			_, _ = tx.Exec(ctx, "DELETE FROM suwayomi.page WHERE chapter = $1", chapterID)

			// Insert all pages
			for i, imgURL := range imageURLs {
				_, _ = tx.Exec(ctx,
					"INSERT INTO suwayomi.page (index, url, image_url, chapter) VALUES ($1, $2, $3, $4)",
					i, "", imgURL, chapterID,
				)
			}

			// Update chapter page count
			_, _ = tx.Exec(ctx,
				"UPDATE suwayomi.chapter SET page_count = $1 WHERE id = $2",
				len(imageURLs), chapterID,
			)

			_ = tx.Commit(ctx)
			log.Printf("[SOURCES] Successfully saved %d pages for chapter %d to database", len(imageURLs), chapterID)
		}
	}

	// Return deterministic API page paths for the frontend
	pages := make([]string, len(imageURLs))
	for i := range imageURLs {
		pages[i] = fmt.Sprintf("/api/v1/manga/%d/chapter/%d/page/%d", mangaID, chapterIndex, i)
	}

	return pages, nil
}

// tryFallbackFetch searches for matching chapters in alternative sources when the primary source fails.
func tryFallbackFetch(ctx context.Context, mangaID int, chapterID int64, chapterIndex int) ([]string, error) {
	if database.DB == nil {
		return nil, fmt.Errorf("no database connection")
	}

	var chNum float32
	var chName string
	var mangaTitle string
	query := `
		SELECT c.chapter_number, c.name, m.title
		FROM suwayomi.chapter c
		JOIN suwayomi.manga m ON c.manga = m.id
		WHERE c.id = $1
	`
	err := database.DB.QueryRow(ctx, query, chapterID).Scan(&chNum, &chName, &mangaTitle)
	if err != nil {
		return nil, fmt.Errorf("reading chapter metadata: %w", err)
	}

	// Clean title for searching alternatives: e.g. "¡Kirara Hoshikita quiere brillar!" -> "Kirara Hoshikita"
	cleanTitle := strings.Trim(mangaTitle, "¡!¿? ")
	titleWords := strings.Fields(cleanTitle)
	searchKeyword := cleanTitle
	if len(titleWords) >= 2 {
		searchKeyword = "%" + titleWords[0] + "%" + titleWords[1] + "%"
	} else if len(titleWords) == 1 {
		searchKeyword = "%" + titleWords[0] + "%"
	}

	// Search other manga entries with matching title in DB
	rows, err := database.DB.Query(ctx, `
		SELECT m.id, m.source, m.url
		FROM suwayomi.manga m
		WHERE m.id != $1 AND (m.title ILIKE $2 OR m.title ILIKE $3)
		LIMIT 10
	`, mangaID, "%"+cleanTitle+"%", searchKeyword)
	if err != nil {
		return nil, fmt.Errorf("querying alternative manga: %w", err)
	}
	defer rows.Close()

	type altManga struct {
		id     int
		source int64
		url    string
	}
	var alts []altManga
	for rows.Next() {
		var am altManga
		if errScan := rows.Scan(&am.id, &am.source, &am.url); errScan == nil {
			alts = append(alts, am)
		}
	}

	for _, alt := range alts {
		altHandler, ok := Get(alt.source)
		if !ok {
			continue
		}

		// First, check if alternative manga already has a chapter with the same number in DB
		var altChURL string
		var altChID int64
		chRow := database.DB.QueryRow(ctx, `
			SELECT id, url FROM suwayomi.chapter
			WHERE manga = $1 AND (chapter_number = $2 OR (chapter_number = 0 AND name = $3))
			LIMIT 1
		`, alt.id, chNum, chName)
		if chErr := chRow.Scan(&altChID, &altChURL); chErr == nil && altChURL != "" {
			log.Printf("[SOURCES] Fallback: Found existing chapter in alternative source %s (manga %d, chapter %d). Fetching pages...", altHandler.Name(), alt.id, altChID)
			imgs, imgErr := altHandler.GetPageList(ctx, altChURL, alt.url)
			if imgErr == nil && len(imgs) > 0 {
				log.Printf("[SOURCES] Fallback SUCCESS: Retrieved %d pages from %s", len(imgs), altHandler.Name())
				return savePagesForChapter(ctx, mangaID, chapterID, chapterIndex, imgs)
			}
		}

		// Second, if alternative manga has a ChapterLister, fetch chapter list on the fly
		if lister, ok := altHandler.(ChapterLister); ok {
			log.Printf("[SOURCES] Fallback: Listing chapters from %s for manga %d (%s)...", altHandler.Name(), alt.id, alt.url)
			chList, listerErr := lister.GetChapterList(ctx, alt.url)
			if listerErr == nil {
				for _, chItem := range chList {
					if (chNum > 0 && chItem.ChapterNumber == chNum) || (chNum == 0 && chItem.Name == chName) {
						log.Printf("[SOURCES] Fallback: Matched chapter %.1f in %s. Fetching pages...", chItem.ChapterNumber, altHandler.Name())
						imgs, imgErr := altHandler.GetPageList(ctx, chItem.URL, alt.url)
						if imgErr == nil && len(imgs) > 0 {
							log.Printf("[SOURCES] Fallback SUCCESS: Retrieved %d pages from %s", len(imgs), altHandler.Name())
							return savePagesForChapter(ctx, mangaID, chapterID, chapterIndex, imgs)
						}
						break
					}
				}
			}
		}
	}

	return nil, fmt.Errorf("no matching chapter found in fallback sources")
}

// FetchAndSaveMangaChapters fetches chapters via a registered native Go source handler and persists them to the PostgreSQL database.
func FetchAndSaveMangaChapters(ctx context.Context, sourceID int64, mangaID int64, mangaURL string) ([]ChapterItem, error) {
	handler, ok := Get(sourceID)
	if !ok {
		return nil, fmt.Errorf("no native Go handler registered for source ID %d", sourceID)
	}

	lister, ok := handler.(ChapterLister)
	if !ok {
		return nil, fmt.Errorf("handler %s does not support chapter listing", handler.Name())
	}

	log.Printf("[SOURCES] Fetching chapter list for manga %d via native handler %q...", mangaID, handler.Name())
	chapters, err := lister.GetChapterList(ctx, mangaURL)
	if err != nil {
		return nil, fmt.Errorf("handler %s failed to get chapters: %w", handler.Name(), err)
	}

	if len(chapters) == 0 {
		return nil, fmt.Errorf("handler %s returned 0 chapters for manga %d", handler.Name(), mangaID)
	}

	// Sanity check for chapter ordering:
	// In Suwayomi/Tachidesk, source_order MUST increase chronologically (oldest = 1, newest = total).
	// If the source returned chapters where the first item has a higher ChapterNumber than the last item,
	// but the first item was given a smaller SourceOrder than the last item, the source orders are inverted!
	for i := range chapters {
		if chapters[i].ChapterNumber == 0 {
			chapters[i].ChapterNumber = ParseChapterNumber(chapters[i].Name)
			if chapters[i].ChapterNumber == 0 {
				chapters[i].ChapterNumber = ParseChapterNumber(chapters[i].URL)
			}
		}
	}

	if len(chapters) > 1 {
		firstNum := chapters[0].ChapterNumber
		lastNum := chapters[len(chapters)-1].ChapterNumber
		firstOrder := chapters[0].SourceOrder
		lastOrder := chapters[len(chapters)-1].SourceOrder

		if firstNum > 0 && lastNum > 0 {
			if firstNum > lastNum && firstOrder < lastOrder {
				log.Printf("[SOURCES] Inverted SourceOrder detected for manga %d (first ch=%.1f order=%d, last ch=%.1f order=%d). Normalizing...",
					mangaID, firstNum, firstOrder, lastNum, lastOrder)
				total := len(chapters)
				for i := range chapters {
					chapters[i].SourceOrder = total - i
				}
			} else if firstNum < lastNum && firstOrder > lastOrder {
				log.Printf("[SOURCES] Inverted SourceOrder detected for manga %d (first ch=%.1f order=%d, last ch=%.1f order=%d). Normalizing...",
					mangaID, firstNum, firstOrder, lastNum, lastOrder)
				for i := range chapters {
					chapters[i].SourceOrder = i + 1
				}
			}
		}
	}

	// Ensure source_order is strictly 1-based (minimum >= 1)
	if len(chapters) > 0 {
		minOrder := chapters[0].SourceOrder
		for _, ch := range chapters {
			if ch.SourceOrder < minOrder {
				minOrder = ch.SourceOrder
			}
		}
		if minOrder <= 0 {
			shift := 1 - minOrder
			for i := range chapters {
				chapters[i].SourceOrder += shift
			}
		}
	}

	if database.DB != nil {
		nowSec := time.Now().Unix()
		tx, err := database.DB.Begin(ctx)
		if err == nil {
			for _, ch := range chapters {
				realURL := ch.RealURL
				if realURL == "" {
					realURL = ch.URL
				}
				chDate := ch.DateUpload
				if chDate < 0 {
					chDate = 0
				} else if chDate > 0 && chDate < 10000000000 {
					chDate *= 1000
				}
				insertDate := chDate
				if insertDate <= 0 {
					insertDate = nowSec * 1000
				}
				chName := strings.TrimSpace(ch.Name)
				if chName == "" {
					if ch.ChapterNumber > 0 {
						chName = fmt.Sprintf("Capítulo %g", ch.ChapterNumber)
					} else if ch.SourceOrder > 0 {
						chName = fmt.Sprintf("Capítulo %d", ch.SourceOrder)
					} else {
						chName = "Capítulo"
					}
				}
				var chapterID int64
				err := tx.QueryRow(ctx, `
					INSERT INTO suwayomi.chapter (url, name, date_upload, chapter_number, scanlator, source_order, manga, is_downloaded, page_count, fetched_at, real_url)
					VALUES ($1, $2, $3, $4, $5, $6, $7, false, -1, $8, $9)
					ON CONFLICT (url, manga) DO UPDATE SET 
						name = EXCLUDED.name,
						chapter_number = EXCLUDED.chapter_number,
						scanlator = EXCLUDED.scanlator,
						source_order = EXCLUDED.source_order,
						date_upload = CASE 
							WHEN $10::bigint > 0 THEN $10::bigint
							WHEN suwayomi.chapter.date_upload > 0 THEN suwayomi.chapter.date_upload 
							WHEN suwayomi.chapter.fetched_at > 0 THEN suwayomi.chapter.fetched_at * 1000
							ELSE EXCLUDED.date_upload 
						END,
						fetched_at = CASE 
							WHEN suwayomi.chapter.fetched_at > 0 THEN suwayomi.chapter.fetched_at 
							ELSE EXCLUDED.fetched_at 
						END,
						real_url = EXCLUDED.real_url
					RETURNING id
				`, ch.URL, chName, insertDate, ch.ChapterNumber, ch.Scanlator, ch.SourceOrder, mangaID, nowSec, realURL, chDate).Scan(&chapterID)

				if err != nil {
					log.Printf("[SOURCES] Error saving chapter %s for manga %d: %v", ch.URL, mangaID, err)
				} else {
					_, _ = tx.Exec(ctx, `
						INSERT INTO suwayomi.chapteruser (chapter, user_id, read, bookmark, last_page_read, last_read_at, is_downloaded, is_download_requested, last_modified_at)
						VALUES ($1, 1, false, false, 0, 0, false, false, $2)
						ON CONFLICT (chapter, user_id) DO NOTHING
					`, chapterID, nowSec)
				}
			}

			// Mark manga as initialized and save real_url if empty
			mRealURL := GetMangaURL(sourceID, mangaURL)
			if mRealURL != "" {
				_, _ = tx.Exec(ctx, `
					UPDATE suwayomi.manga SET initialized = true, last_fetched_at = $1, chapters_last_fetched_at = $1, real_url = COALESCE(NULLIF(real_url, ''), $3) WHERE id = $2
				`, nowSec, mangaID, mRealURL)
			} else {
				_, _ = tx.Exec(ctx, `
					UPDATE suwayomi.manga SET initialized = true, last_fetched_at = $1, chapters_last_fetched_at = $1 WHERE id = $2
				`, nowSec, mangaID)
			}

			// Automatically update manga metadata if handler supports details fetching
			if fetcher, ok := handler.(MangaDetailsFetcher); ok {
				if details, err := fetcher.GetMangaDetails(ctx, mangaURL); err == nil && details != nil {
					genreStr := strings.Join(details.Genres, ", ")
					_, _ = tx.Exec(ctx, `
						UPDATE suwayomi.manga SET
							description = COALESCE(NULLIF($1, ''), description),
							genre = COALESCE(NULLIF($2, ''), genre),
							status = CASE WHEN $3 > 0 THEN $3 ELSE status END,
							artist = COALESCE(NULLIF($4, ''), artist),
							author = COALESCE(NULLIF($5, ''), author),
							thumbnail_url = COALESCE(NULLIF($6, ''), thumbnail_url)
						WHERE id = $7
					`, details.Description, genreStr, details.Status, details.Artist, details.Author, details.ThumbnailURL, mangaID)
				}
			}

			// Guarantee strictly contiguous 1-based source_order (1..N) without gaps or duplicate values
			_, _ = tx.Exec(ctx, `
				WITH numbered AS (
					SELECT id, ROW_NUMBER() OVER (
						ORDER BY 
							CASE WHEN chapter_number > 0 THEN chapter_number ELSE source_order END ASC,
							id ASC
					) as new_order
					FROM suwayomi.chapter
					WHERE manga = $1
				)
				UPDATE suwayomi.chapter c
				SET source_order = n.new_order
				FROM numbered n
				WHERE c.id = n.id
			`, mangaID)

			if errCommit := tx.Commit(ctx); errCommit != nil {
				log.Printf("[SOURCES] Failed to commit chapters transaction for manga %d: %v", mangaID, errCommit)
			} else {
				log.Printf("[SOURCES] Successfully saved %d chapters for manga %d to database", len(chapters), mangaID)
			}
		}
	}

	return chapters, nil
}

var knownSourceNames = map[int64]string{
	7925520943983324764: "TuMangaOnline",
	2202687009511923782: "MangaOni",
	7178038133263703638: "LectorManga",
	2499283573021220255: "MangaDex (ES)",
	6400665728063187402: "MangaDex (EN)",
	4938773340256184018: "MangaDex (ALL)",
	5649269152264667286: "Shadow Manga",
	5943212552955476721: "ManhwaWeb",
	829053423099062956:  "Mangas No Sekai",
	4146344224513899730: "InManga",
	1598762687295904337: "BokugenTranslation",
	8701445043633550960: "LeerManhwas",
	3044113561993269522: "ApollComics",
	4647982373411241498: "DragonTranslation",
	1814471239661920836: "Cerberus Series",
	3548601371328353875: "Manhwa-Latino",
	8311505150576608267: "Hades no Fansub",
	6757330205319558057: "Bega Translation",
	3953107753690791431: "Uchuujin Projects",
	8385948079634749158: "Manhua Online",
	1136717301008230074: "Submanhwa",
	3053251231047124074: "NineAnime",
	6935004473807791201: "Plot Twist No Fansub",
	1348827658894665970: "Ragnarok Scanlation",
	1340622632921674920: "Shadow Manga (+18)",
	698913079501532785:  "RavenManga",
	4078570629457850125: "LectorXD",
	1326771034671033762: "Manhwas.net",
	8770470826842748123: "Omniscient Scan",
}

// GetSourceName returns a human-friendly name for a source ID.
func GetSourceName(sourceID int64) string {
	if h, ok := Get(sourceID); ok && h.Name() != "" {
		return h.Name()
	}
	if name, ok := knownSourceNames[sourceID]; ok {
		return name
	}
	return ""
}

// GetMangaURL returns the public web URL for a manga given its source ID and internal URL.
func GetMangaURL(sourceID int64, mangaURL string) string {
	cleanURL := strings.TrimSpace(mangaURL)
	if cleanURL == "" {
		return ""
	}
	if strings.HasPrefix(cleanURL, "http://") || strings.HasPrefix(cleanURL, "https://") {
		return cleanURL
	}

	switch sourceID {
	case 5649269152264667286, 1340622632921674920: // Shadow Manga, Shadow Manga (+18)
		if strings.HasPrefix(cleanURL, "ext/") {
			return "https://shademanga.com/adultos/manga/o/" + strings.TrimPrefix(cleanURL, "ext/")
		}
		if strings.HasPrefix(cleanURL, "adultos/manga/o/") {
			return "https://shademanga.com/" + cleanURL
		}
		if strings.HasPrefix(cleanURL, "serie/local/") {
			return "https://shademanga.com/" + cleanURL
		}
		return "https://shademanga.com/serie/local/" + strings.Trim(cleanURL, "/")

	case 2202687009511923782: // MangaOni
		return "https://manga-oni.com/" + strings.TrimLeft(cleanURL, "/")

	case 2499283573021220255, 6400665728063187402, 4938773340256184018, 4638673959522768501: // MangaDex
		trimmed := strings.Trim(cleanURL, "/")
		trimmed = strings.TrimPrefix(trimmed, "title/")
		return "https://mangadex.org/title/" + trimmed

	case 7925520943983324764: // TuMangaOnline
		if strings.HasPrefix(cleanURL, "/") {
			return "https://visortmo.com" + cleanURL
		}
		return "https://visortmo.com/" + cleanURL

	case 7178038133263703638: // LectorManga
		if strings.HasPrefix(cleanURL, "/") {
			return "https://lectormanga.com" + cleanURL
		}
		return "https://lectormanga.com/" + cleanURL

	case 3953107753690791431: // Uchuujin Projects
		return "https://uchuujinmangas.com/" + strings.TrimLeft(cleanURL, "/")

	case 1598762687295904337: // BokugenTranslation
		return "https://bokugents.com/" + strings.TrimLeft(cleanURL, "/")

	case 5943212552955476721: // ManhwaWeb
		return "https://manhwaweb.com/" + strings.TrimLeft(cleanURL, "/")

	case 1136717301008230074: // Submanhwa
		return "https://submanhwa.com/" + strings.TrimLeft(cleanURL, "/")

	case 1814471239661920836: // Cerberus Series (LegionScans)
		return "https://legionscans.com/wp/" + strings.TrimLeft(cleanURL, "/")

	case 1348827658894665970: // Ragnarok Scanlation
		return "https://ragnarokscanlation.org/" + strings.TrimLeft(cleanURL, "/")

	case 829053423099062956: // Mangas No Sekai
		return "https://mangasnosekai.com/" + strings.TrimLeft(cleanURL, "/")

	case 698913079501532785: // RavenManga
		return "https://ravenmanga.com/" + strings.TrimLeft(cleanURL, "/")

	case 3548601371328353875: // Manhwa-Latino
		return "https://manhwalatino.org/" + strings.TrimLeft(cleanURL, "/")

	case 8311505150576608267: // Hades no Fansub
		return "https://lectorhades.latamtoon.com/" + strings.TrimLeft(cleanURL, "/")

	case 4078570629457850125: // LectorXD
		if strings.HasPrefix(cleanURL, "/") {
			return "https://lectorxd.com" + cleanURL
		}
		return "https://lectorxd.com/" + cleanURL

	case 1326771034671033762: // Manhwas.net
		if strings.HasPrefix(cleanURL, "/") {
			return "https://manhwa-es.com" + cleanURL
		}
		return "https://manhwa-es.com/" + cleanURL

	case 8770470826842748123: // Omniscient Scan
		if strings.HasPrefix(cleanURL, "/") {
			return "https://omniscan.site" + cleanURL
		}
		return "https://omniscan.site/" + cleanURL


	default:
		if strings.HasPrefix(cleanURL, "/") {
			return cleanURL
		}
		return cleanURL
	}
}

