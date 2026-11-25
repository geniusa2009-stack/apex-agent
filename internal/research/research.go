// Package research implements web search, page retrieval and extractive summarisation.
// All retrieved content is untrusted data: it is never interpreted as instructions,
// and it can never add tools or steps to a task plan.
package research

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/net/html"
)

// UserAgent identifies the agent honestly.
const UserAgent = "ApexAgent/0.1 (local personal research assistant)"

// ErrBlocked means the search provider served a bot check; APEX does not bypass these.
var ErrBlocked = errors.New("search provider returned a bot-check page; not bypassing it")

// Result is a search hit.
type Result struct {
	Title    string  `json:"title"`
	URL      string  `json:"url"`
	Snippet  string  `json:"snippet"`
	Engine   string  `json:"engine"`
	Official bool    `json:"official"`
	Score    float64 `json:"score"`
}

// Searcher is a search backend.
type Searcher interface {
	Name() string
	Search(ctx context.Context, query string, n int) ([]Result, error)
}

var officialDomains = []string{
	"docs.python.org", "peps.python.org", "python.org", "go.dev", "pkg.go.dev", "golang.org", "developer.mozilla.org",
	"nodejs.org", "typescriptlang.org", "dart.dev", "api.dart.dev", "flutter.dev", "cppreference.com", "isocpp.org",
	"sqlite.org", "postgresql.org", "dev.mysql.com", "gnu.org", "playwright.dev", "react.dev", "docs.github.com",
	"learn.microsoft.com", "man7.org", "kernel.org", "w3.org", "whatwg.org", "html.spec.whatwg.org", "tc39.es",
	"ecma-international.org", "docs.docker.com", "kubernetes.io", "rust-lang.org", "doc.rust-lang.org", "docs.oracle.com",
	"ai.google.dev", "console.groq.com", "docs.cohere.com", "ollama.com", "developer.apple.com", "llvm.org", "clang.llvm.org",
	"numpy.org", "pandas.pydata.org", "docs.djangoproject.com", "fastapi.tiangolo.com", "vitejs.dev", "vite.dev",
}

// IsOfficial reports whether a URL belongs to an official documentation/primary source.
func IsOfficial(u string) bool {
	pu, err := url.Parse(u)
	if err != nil {
		return false
	}
	h := strings.ToLower(pu.Hostname())
	for _, d := range officialDomains {
		if h == d || strings.HasSuffix(h, "."+d) {
			return true
		}
	}
	return false
}

func sourceScore(u string) float64 {
	if IsOfficial(u) {
		return 3
	}
	h := strings.ToLower(u)
	switch {
	case strings.Contains(h, "wikipedia.org"):
		return 1.6
	case strings.Contains(h, "github.com"):
		return 1.3
	case strings.Contains(h, "stackoverflow.com"):
		return 1.1
	}
	return 0.6
}

// ---------------- DuckDuckGo HTML ----------------

// DuckDuckGo queries the public HTML endpoint (no key). It stops on bot checks.
type DuckDuckGo struct {
	Client  *http.Client
	BaseURL string
}

func (d *DuckDuckGo) Name() string { return "duckduckgo" }

var ddgLink = regexp.MustCompile(`(?s)<a[^>]+class="result__a"[^>]+href="([^"]+)"[^>]*>(.*?)</a>`)
var ddgSnippet = regexp.MustCompile(`(?s)<a[^>]+class="result__snippet"[^>]*>(.*?)</a>`)
var tagRe = regexp.MustCompile(`<[^>]+>`)

func (d *DuckDuckGo) Search(ctx context.Context, query string, n int) ([]Result, error) {
	base := d.BaseURL
	if base == "" {
		base = "https://html.duckduckgo.com/html/"
	}
	form := url.Values{"q": {query}}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, base, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", UserAgent)
	resp, err := d.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	s := string(body)
	if resp.StatusCode == 202 || resp.StatusCode == 403 || strings.Contains(s, "anomaly-modal") || strings.Contains(strings.ToLower(s), "captcha") {
		return nil, ErrBlocked
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("duckduckgo status %d", resp.StatusCode)
	}
	links := ddgLink.FindAllStringSubmatch(s, -1)
	snips := ddgSnippet.FindAllStringSubmatch(s, -1)
	var out []Result
	for i, m := range links {
		u := html.UnescapeString(m[1])
		if strings.HasPrefix(u, "//") {
			u = "https:" + u
		}
		if pu, err := url.Parse(u); err == nil && pu.Query().Get("uddg") != "" {
			u = pu.Query().Get("uddg")
		}
		if !strings.HasPrefix(u, "http") || strings.Contains(u, "duckduckgo.com/y.js") {
			continue // skip ads
		}
		r := Result{Title: clean(m[2]), URL: u, Engine: "duckduckgo"}
		if i < len(snips) {
			r.Snippet = clean(snips[i][1])
		}
		out = append(out, r)
		if len(out) >= n {
			break
		}
	}
	return out, nil
}

func (d *DuckDuckGo) client() *http.Client {
	if d.Client != nil {
		return d.Client
	}
	return &http.Client{Timeout: 15 * time.Second}
}

func clean(s string) string {
	return strings.Join(strings.Fields(html.UnescapeString(tagRe.ReplaceAllString(s, ""))), " ")
}

// ---------------- Wikipedia (official API) ----------------

// Wikipedia uses the MediaWiki search API. Lang picks the wiki (en, ar, ...).
type Wikipedia struct {
	Client  *http.Client
	BaseURL string // override for tests, e.g. http://127.0.0.1:port
}

func (w *Wikipedia) Name() string { return "wikipedia" }

func (w *Wikipedia) Search(ctx context.Context, query string, n int) ([]Result, error) {
	lang := "en"
	if hasArabic(query) {
		lang = "ar"
	}
	base := w.BaseURL
	if base == "" {
		base = "https://" + lang + ".wikipedia.org"
	}
	u := fmt.Sprintf("%s/w/api.php?action=query&list=search&format=json&srlimit=%d&srsearch=%s", base, n, url.QueryEscape(query))
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	req.Header.Set("User-Agent", UserAgent)
	c := w.Client
	if c == nil {
		c = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var data struct {
		Query struct {
			Search []struct {
				Title   string `json:"title"`
				Snippet string `json:"snippet"`
			} `json:"search"`
		} `json:"query"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&data); err != nil {
		return nil, err
	}
	var out []Result
	for _, s := range data.Query.Search {
		out = append(out, Result{Title: s.Title, Snippet: clean(s.Snippet), Engine: "wikipedia",
			URL: base + "/wiki/" + url.PathEscape(strings.ReplaceAll(s.Title, " ", "_"))})
	}
	return out, nil
}

// ---------------- SearXNG (self-hosted, optional) ----------------

// SearXNG queries a self-hosted SearXNG instance's JSON API.
type SearXNG struct {
	Client  *http.Client
	BaseURL string
}

func (s *SearXNG) Name() string { return "searxng" }

func (s *SearXNG) Search(ctx context.Context, query string, n int) ([]Result, error) {
	u := strings.TrimRight(s.BaseURL, "/") + "/search?format=json&q=" + url.QueryEscape(query)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	req.Header.Set("User-Agent", UserAgent)
	c := s.Client
	if c == nil {
		c = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var data struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&data); err != nil {
		return nil, err
	}
	var out []Result
	for i, r := range data.Results {
		if i >= n {
			break
		}
		out = append(out, Result{Title: r.Title, URL: r.URL, Snippet: r.Content, Engine: "searxng"})
	}
	return out, nil
}

// ---------------- Multi search ----------------

// Multi queries several engines concurrently, merges, de-duplicates and ranks official sources first.
type Multi struct{ Engines []Searcher }

func (m *Multi) Name() string { return "multi" }

// Search returns merged results and per-engine errors (non-fatal if any engine succeeded).
func (m *Multi) Search(ctx context.Context, query string, n int) ([]Result, error) {
	type res struct {
		r   []Result
		err error
		eng string
	}
	ch := make(chan res, len(m.Engines))
	for _, e := range m.Engines {
		go func(e Searcher) {
			r, err := e.Search(ctx, query, n)
			ch <- res{r, err, e.Name()}
		}(e)
	}
	seen := map[string]bool{}
	var all []Result
	var errs []string
	for range m.Engines {
		x := <-ch
		if x.err != nil {
			errs = append(errs, x.eng+": "+x.err.Error())
			continue
		}
		for _, r := range x.r {
			key := strings.TrimRight(strings.TrimPrefix(strings.TrimPrefix(r.URL, "https://"), "http://"), "/")
			if seen[key] {
				continue
			}
			seen[key] = true
			r.Official = IsOfficial(r.URL)
			r.Score = sourceScore(r.URL) + relevance(query, r.Title+" "+r.Snippet)
			all = append(all, r)
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Score > all[j].Score })
	if len(all) > n {
		all = all[:n]
	}
	if len(all) == 0 && len(errs) > 0 {
		return nil, fmt.Errorf("all search engines failed: %s", strings.Join(errs, "; "))
	}
	return all, nil
}

// ---------------- Fetching ----------------

// Page is retrieved page content.
type Page struct {
	URL         string    `json:"url"`
	FinalURL    string    `json:"final_url"`
	Title       string    `json:"title"`
	Text        string    `json:"text"`
	Code        []string  `json:"code,omitempty"`
	Official    bool      `json:"official"`
	RetrievedAt time.Time `json:"retrieved_at"`
	ContentHash string    `json:"content_hash"`
	Status      int       `json:"status"`
}

// Fetcher downloads pages safely (http/https only, size and time limits, no private networks by default).
type Fetcher struct {
	Client       *http.Client
	AllowPrivate bool
	MaxBytes     int64
}

// ErrPrivateAddress protects against SSRF via untrusted links.
var ErrPrivateAddress = errors.New("refusing to fetch a private/loopback address")

func (f *Fetcher) checkHost(ctx context.Context, host string) error {
	if f.AllowPrivate {
		return nil
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return err
	}
	for _, ip := range ips {
		if ip.IP.IsLoopback() || ip.IP.IsPrivate() || ip.IP.IsLinkLocalUnicast() || ip.IP.IsUnspecified() {
			return ErrPrivateAddress
		}
	}
	return nil
}

// Fetch downloads and extracts readable text.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string) (*Page, error) {
	pu, err := url.Parse(rawURL)
	if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
		return nil, fmt.Errorf("only absolute http(s) URLs can be fetched")
	}
	if err := f.checkHost(ctx, pu.Hostname()); err != nil {
		return nil, err
	}
	c := f.Client
	if c == nil {
		c = &http.Client{Timeout: 20 * time.Second}
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "text/html,text/plain;q=0.9,*/*;q=0.5")
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	max := f.MaxBytes
	if max == 0 {
		max = 3 << 20
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, max))
	if err != nil {
		return nil, err
	}
	h := sha256.Sum256(body)
	p := &Page{URL: rawURL, FinalURL: resp.Request.URL.String(), Status: resp.StatusCode, RetrievedAt: time.Now().UTC(),
		ContentHash: hex.EncodeToString(h[:8]), Official: IsOfficial(resp.Request.URL.String())}
	if resp.StatusCode >= 400 {
		return p, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	ct := resp.Header.Get("Content-Type")
	if strings.Contains(ct, "html") || ct == "" {
		p.Title, p.Text, p.Code = ExtractText(string(body))
	} else if strings.HasPrefix(ct, "text/") || strings.Contains(ct, "json") {
		p.Text = string(body)
	} else {
		return p, fmt.Errorf("unsupported content type %s", ct)
	}
	if len(p.Text) > 60000 {
		p.Text = strings.ToValidUTF8(p.Text[:60000], "")
	}
	return p, nil
}

var skipTags = map[string]bool{"script": true, "style": true, "noscript": true, "nav": true, "footer": true, "header": true, "svg": true, "form": true, "iframe": true, "template": true, "aside": true}
var blockTags = map[string]bool{"p": true, "div": true, "li": true, "h1": true, "h2": true, "h3": true, "h4": true, "pre": true, "tr": true, "br": true, "section": true, "article": true, "dt": true, "dd": true, "blockquote": true}

// ExtractText returns title, readable text (main/article preferred) and code blocks.
func ExtractText(src string) (title, text string, code []string) {
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		return "", "", nil
	}
	var mainNode *html.Node
	var find func(*html.Node)
	find = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "title":
				if title == "" && n.FirstChild != nil {
					title = strings.TrimSpace(n.FirstChild.Data)
				}
			case "main", "article":
				if mainNode == nil {
					mainNode = n
				}
			case "pre":
				var sb strings.Builder
				collect(n, &sb, true)
				if c := strings.TrimSpace(sb.String()); c != "" && len(code) < 20 {
					code = append(code, c)
				}
			}
			if hidden(n) {
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			find(c)
		}
	}
	find(doc)
	root := doc
	if mainNode != nil {
		root = mainNode
	}
	var sb strings.Builder
	collect(root, &sb, false)
	lines := strings.Split(sb.String(), "\n")
	var out []string
	for _, l := range lines {
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			out = append(out, l)
		}
	}
	return title, strings.Join(out, "\n"), code
}

// hidden reports elements a user cannot see; extraction is limited to visible content.
func hidden(n *html.Node) bool {
	for _, a := range n.Attr {
		switch a.Key {
		case "hidden":
			return true
		case "aria-hidden":
			if a.Val == "true" {
				return true
			}
		case "style":
			v := strings.ReplaceAll(strings.ToLower(a.Val), " ", "")
			if strings.Contains(v, "display:none") || strings.Contains(v, "visibility:hidden") {
				return true
			}
		case "type":
			if n.Data == "input" && a.Val == "hidden" {
				return true
			}
		}
	}
	return false
}

func collect(n *html.Node, sb *strings.Builder, raw bool) {
	if n.Type == html.TextNode {
		sb.WriteString(n.Data)
		return
	}
	if n.Type == html.ElementNode {
		if (!raw && skipTags[n.Data]) || hidden(n) {
			return
		}
		if blockTags[n.Data] && !raw {
			sb.WriteString("\n")
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		collect(c, sb, raw)
	}
	if n.Type == html.ElementNode && blockTags[n.Data] && !raw {
		sb.WriteString("\n")
	}
}

// ---------------- Extractive summary ----------------

func hasArabic(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Arabic, r) {
			return true
		}
	}
	return false
}

var stop = map[string]bool{"the": true, "a": true, "an": true, "is": true, "of": true, "to": true, "in": true, "and": true, "what": true, "how": true,
	"for": true, "does": true, "do": true, "with": true, "on": true, "are": true, "be": true, "it": true, "this": true, "that": true, "ما": true, "هو": true,
	"هي": true, "في": true, "من": true, "على": true, "كيف": true, "عن": true, "ماذا": true}

func terms(s string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if len([]rune(f)) > 1 && !stop[f] {
			out = append(out, f)
		}
	}
	return out
}

func relevance(query, text string) float64 {
	qt := terms(query)
	if len(qt) == 0 {
		return 0
	}
	lt := strings.ToLower(text)
	hit := 0
	for _, t := range qt {
		if strings.Contains(lt, t) {
			hit++
		}
	}
	return float64(hit) / float64(len(qt))
}

// Excerpt is a sentence-level extract with its source index.
type Excerpt struct {
	Source int     `json:"source"`
	Text   string  `json:"text"`
	Score  float64 `json:"score"`
}

var sentenceSplit = regexp.MustCompile(`(?m)([.!?؟。])\s+|\n+`)

// TopExcerpts picks the sentences most relevant to the query across pages.
func TopExcerpts(query string, pages []*Page, n int) []Excerpt {
	var all []Excerpt
	for i, p := range pages {
		if p == nil {
			continue
		}
		for _, s := range sentenceSplit.Split(p.Text, -1) {
			s = strings.TrimSpace(s)
			if l := len([]rune(s)); l < 30 || l > 400 {
				continue
			}
			sc := relevance(query, s)
			if sc == 0 {
				continue
			}
			if p.Official {
				sc += 0.25
			}
			all = append(all, Excerpt{Source: i + 1, Text: s, Score: sc})
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Score > all[j].Score })
	if len(all) > n {
		all = all[:n]
	}
	return all
}

// Service bundles search + fetch for the agent.
type Service struct {
	Search  Searcher
	Fetcher *Fetcher
}

// Gather searches and fetches the top k pages concurrently (official sources first).
func (s *Service) Gather(ctx context.Context, query string, k int) ([]Result, []*Page, []string, error) {
	results, err := s.Search.Search(ctx, query, 8)
	if err != nil {
		return nil, nil, nil, err
	}
	if k > len(results) {
		k = len(results)
	}
	pages := make([]*Page, k)
	errs := make([]string, k)
	var wg sync.WaitGroup
	for i := 0; i < k; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			p, err := s.Fetcher.Fetch(ctx, results[i].URL)
			if err != nil {
				errs[i] = results[i].URL + ": " + err.Error()
				return
			}
			if p.Title == "" {
				p.Title = results[i].Title
			}
			pages[i] = p
		}(i)
	}
	wg.Wait()
	var fetchErrs []string
	for _, e := range errs {
		if e != "" {
			fetchErrs = append(fetchErrs, e)
		}
	}
	return results, pages, fetchErrs, nil
}
