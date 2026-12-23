// SPDX-License-Identifier: MIT

// Command site builds the EmailFilter website: the pages in pages/ and the
// documentation in docs/ wrapped in layout.html, the domain list pages,
// sitemap.xml, robots.txt and llms.txt. It then checks that every internal
// link, anchor and asset resolves.
//
//	go run . -out ../_site -repo ..
//
// SITE_URL is the address the site is served from, with the path it lives
// under, for example https://emailfilter.pejcic.rs/ or https://example.com/emailfilter/.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	ghtml "github.com/yuin/goldmark/renderer/html"
)

const (
	github      = "https://github.com/stefanpejcic/EmailFilter"
	domainsPage = 1000 // domains per list page
)

type site struct {
	src, repo, out string
	origin         string // https://host, no trailing slash
	base           string // path the site lives under, starts and ends with /
	vars           map[string]string
	layout         string
	urls           []string
	llms           []llmsPage
}

type llmsPage struct{ path, title, description, body string }

type meta struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Nav         string `json:"nav"`
	NoCTA       bool   `json:"nocta"`
}

func main() {
	out := flag.String("out", "../_site", "output folder")
	repo := flag.String("repo", "..", "the EmailFilter repository")
	flag.Parse()
	if err := build(".", *repo, *out, os.Getenv("SITE_URL")); err != nil {
		fmt.Fprintln(os.Stderr, "site:", err)
		os.Exit(1)
	}
}

func build(src, repo, out, siteURL string) error {
	if siteURL == "" {
		siteURL = "https://emailfilter.pejcic.rs/"
	}
	u, err := url.Parse(siteURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("SITE_URL %q is not an absolute URL", siteURL)
	}
	s := &site{src: src, repo: repo, out: out, origin: u.Scheme + "://" + u.Host, base: "/" + strings.Trim(u.Path, "/") + "/"}
	if s.base == "//" {
		s.base = "/"
	}
	if err := os.MkdirAll(out, 0o750); err != nil {
		return err
	}
	if err := s.loadVars(); err != nil {
		return err
	}
	steps := []func() error{s.pages, s.docs, s.domainLists, s.extras}
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	if err := copyDir(filepath.Join(src, "static"), out); err != nil {
		return err
	}
	if err := copyDir(filepath.Join(src, "og"), filepath.Join(out, "og")); err != nil {
		return err
	}
	problems := s.check()
	if len(problems) > 0 {
		return fmt.Errorf("%d problems:\n%s", len(problems), strings.Join(problems, "\n"))
	}
	fmt.Printf("built %d pages into %s for %s\n", len(s.urls), out, s.abs("/"))
	return nil
}

// abs is the absolute URL of a site path like /docs/.
func (s *site) abs(p string) string { return s.origin + s.base + strings.TrimPrefix(p, "/") }

func (s *site) read(name string) string {
	b, err := os.ReadFile(filepath.Join(s.src, name))
	if err != nil {
		panic(err)
	}
	return string(b)
}

func (s *site) git(args ...string) string {
	cmd := exec.Command("git", args...)
	cmd.Dir = s.repo
	b, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func countLines(path string) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n := 0
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" && l[0] != '#' {
			n++
		}
	}
	return n
}

func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func (s *site) loadVars() error {
	rel := s.releases()
	version := strings.TrimSpace(readOr(filepath.Join(s.repo, "VERSION"), "0.0.0"))
	date := time.Now().UTC().Format("2006-01-02")
	if len(rel) > 0 {
		version, date = rel[0].version, rel[0].date
	}
	license, err := os.ReadFile(filepath.Join(s.repo, "LICENSE"))
	if err != nil {
		return err
	}
	disposable := countLines(filepath.Join(s.repo, "lists", "disposable_domains.txt"))
	stars, starsBadge, starsLabel := "GitHub", "", ""
	if n, ok := githubStars(); ok {
		stars = "★ " + thousands(n)
		starsBadge = `<span class="stars">` + thousands(n) + `</span>`
		starsLabel = ", " + thousands(n) + " stars"
	}
	s.vars = map[string]string{
		"version":          version,
		"date":             humanDate(date),
		"iso-date":         date,
		"year":             strconv.Itoa(time.Now().UTC().Year()),
		"disposable-count": thousands(disposable),
		"generic-count":    thousands(countLines(filepath.Join(s.src, "data", "generic_domains.txt"))),
		"license-text":     html.EscapeString(string(license)),
		"news-all":         releasesHTML(rel),
		"base":             s.base,
		"github":           github,
		"stars":            stars,
		"stars-badge":      starsBadge,
		"stars-label":      starsLabel,
	}
	cta := regexp.MustCompile(`(?m)^<!--.*-->\n`).ReplaceAllString(s.read("cta.html"), "")
	s.layout = strings.Replace(s.read("layout.html"), "{{cta}}", cta, 1)
	return nil
}

// githubStars reads the star count once at build time, so visitors'
// browsers never call GitHub. GITHUB_TOKEN avoids the anonymous rate limit.
func githubStars() (int, bool) {
	req, err := http.NewRequest(http.MethodGet, "https://api.github.com/repos/stefanpejcic/EmailFilter", nil)
	if err != nil {
		return 0, false
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "emailfilter site build")
	if t := os.Getenv("GITHUB_TOKEN"); t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return 0, false
	}
	defer resp.Body.Close()
	var repo struct {
		Stars *int `json:"stargazers_count"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&repo) != nil || repo.Stars == nil {
		return 0, false
	}
	return *repo.Stars, true
}

func readOr(path, def string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return def
	}
	return string(b)
}

func humanDate(iso string) string {
	t, err := time.Parse("2006-01-02", iso)
	if err != nil {
		return iso
	}
	return t.Format("2 January 2006")
}

var placeholder = regexp.MustCompile(`\{\{([a-z-]+)\}\}`)

func (s *site) fill(text string) string {
	return placeholder.ReplaceAllStringFunc(text, func(m string) string {
		if v, ok := s.vars[m[2:len(m)-2]]; ok {
			return v
		}
		return m
	})
}

type release struct {
	tag, version, date string
	groups             map[string][]string
}

var conventional = regexp.MustCompile(`^(feat|fix|perf)(\([^)]*\))?!?:\s*(.+)$`)

func (s *site) releases() []release {
	var out []release
	tags := strings.Fields(s.git("tag", "--list", "v*", "--sort=-version:refname"))
	semver := regexp.MustCompile(`^v\d+\.\d+\.\d+$`)
	tags = slices.DeleteFunc(tags, func(t string) bool { return !semver.MatchString(t) })
	for i, tag := range tags {
		rng := tag
		if i+1 < len(tags) {
			rng = tags[i+1] + ".." + tag
		}
		r := release{tag: tag, version: tag[1:], date: s.git("log", "-1", "--format=%cs", tag), groups: map[string][]string{}}
		for _, subj := range strings.Split(s.git("log", "--no-merges", "--format=%s", rng), "\n") {
			if m := conventional.FindStringSubmatch(subj); m != nil {
				r.groups[m[1]] = append(r.groups[m[1]], strings.ToUpper(m[3][:1])+m[3][1:])
			}
		}
		out = append(out, r)
	}
	return out
}

func releasesHTML(rel []release) string {
	if len(rel) == 0 {
		return `<p class="muted">No releases yet.</p>`
	}
	var b strings.Builder
	titles := []struct{ key, title string }{{"feat", "New"}, {"fix", "Fixed"}, {"perf", "Faster"}}
	for i, r := range rel {
		latest := ""
		if i == 0 {
			latest = `<span class="latest">Latest</span>`
		}
		fmt.Fprintf(&b, `<article class="release" id="v%s"><header><h2><a href="%s/releases/tag/%s">EmailFilter %s</a>%s</h2><time datetime="%s">%s</time></header>`,
			r.version, github, r.tag, r.version, latest, r.date, humanDate(r.date))
		any := false
		for _, t := range titles {
			if len(r.groups[t.key]) == 0 {
				continue
			}
			any = true
			fmt.Fprintf(&b, "<h3>%s</h3><ul>", t.title)
			for _, item := range r.groups[t.key] {
				fmt.Fprintf(&b, "<li>%s</li>", html.EscapeString(item))
			}
			b.WriteString("</ul>")
		}
		if !any {
			b.WriteString(`<p class="muted">Maintenance release: tests, documentation and build updates.</p>`)
		}
		fmt.Fprintf(&b, `<p class="release-links"><a href="%s/releases/tag/%s">Release notes</a> · <code>ghcr.io/stefanpejcic/emailfilter:%s</code></p></article>`, github, r.tag, r.version)
	}
	return b.String()
}

var metaComment = regexp.MustCompile(`<!--meta (.+?) -->\n?`)

// render wraps content in the layout and writes it to the page for p.
func (s *site) render(p string, m meta, content, head string) error {
	title := "EmailFilter: self-hosted email validation API and disposable email checker"
	if m.Title != "" {
		title = m.Title + " · EmailFilter"
	}
	layout := s.layout
	if m.NoCTA {
		layout = regexp.MustCompile(`(?s)<section class="end">.*?</section>\n?`).ReplaceAllString(layout, "")
	}
	if head == "" {
		head = s.structured(m, p, content)
	}
	page := strings.NewReplacer(
		"{{title}}", html.EscapeString(title),
		"{{description}}", html.EscapeString(m.Description),
		"{{canonical}}", s.abs(p),
		"{{og}}", s.abs(s.ogFor(p)),
		"{{head}}", head,
		"{{content}}", content,
	).Replace(layout)
	page = strings.ReplaceAll(page, `data-nav="`+m.Nav+`"`, `aria-current="page"`)
	page = s.rebase(s.fill(page))
	file := filepath.Join(s.out, filepath.FromSlash(strings.TrimPrefix(p, "/")))
	if strings.HasSuffix(p, "/") {
		file = filepath.Join(file, "index.html")
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(page), 0o600)
}

var listPage = regexp.MustCompile(`-page-\d+$`)

// ogFor is the social image of a page: its own from site/og, the image of
// its domain list for the pages of a list, or the main image.
func (s *site) ogFor(p string) string {
	name := listPage.ReplaceAllString(strings.ReplaceAll(strings.Trim(p, "/"), "/", "-"), "")
	if name != "" {
		if _, err := os.Stat(filepath.Join(s.src, "og", name+".png")); err == nil {
			return "/og/" + name + ".png"
		}
	}
	return "/og/og.png"
}

var rootLink = regexp.MustCompile(`(\s(?:href|src|action|content)=")/([^/"])`)

// rebase points root-relative links at the folder the site is served from.
func (s *site) rebase(page string) string {
	if s.base == "/" {
		return page
	}
	page = rootLink.ReplaceAllString(page, "${1}"+s.base+"${2}")
	return strings.ReplaceAll(page, `href="/"`, `href="`+s.base+`"`)
}

func (s *site) pages() error {
	dir := filepath.Join(s.src, "pages")
	return filepath.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(file, ".html") {
			return err
		}
		rel, _ := filepath.Rel(dir, file)
		raw, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		var m meta
		if mm := metaComment.FindSubmatch(raw); mm != nil {
			if err := json.Unmarshal([]byte(s.fill(string(mm[1]))), &m); err != nil {
				return fmt.Errorf("%s: meta: %w", rel, err)
			}
		}
		content := s.fill(metaComment.ReplaceAllString(string(raw), ""))
		p := "/" + strings.TrimSuffix(filepath.ToSlash(rel), "index.html")
		head := ""
		if rel == "404.html" {
			head = `<meta name="robots" content="noindex">`
			m.NoCTA = true
		}
		if err := s.render(p, m, content, head); err != nil {
			return err
		}
		if rel != "404.html" && !strings.HasPrefix(p, "/domain/") {
			s.urls = append(s.urls, s.abs(p))
			s.llms = append(s.llms, llmsPage{p, orDefault(m.Title, "Home"), m.Description, plainText(content)})
		}
		return nil
	})
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

var (
	tagStrip = []struct {
		re   *regexp.Regexp
		with string
	}{
		{regexp.MustCompile(`(?s)<(script|style|svg|nav|form)[^>]*>.*?</(script|style|svg|nav|form)>`), ""},
		{regexp.MustCompile(`<h[1-4][^>]*>`), "\n\n## "},
		{regexp.MustCompile(`<li[^>]*>`), "\n- "},
		{regexp.MustCompile(`</(p|h[1-4]|tr|summary|div|pre)>`), "\n"},
		{regexp.MustCompile(`<[^>]+>`), " "},
		{regexp.MustCompile(`[ \t]+`), " "},
		{regexp.MustCompile(` *\n *`), "\n"},
		{regexp.MustCompile(`\n{3,}`), "\n\n"},
	}
)

// plainText is the text of a page for llms-full.txt and FAQ answers.
func plainText(h string) string {
	for i, r := range tagStrip {
		h = r.re.ReplaceAllString(h, r.with)
		if i == 4 {
			h = html.UnescapeString(h)
		}
	}
	return strings.TrimSpace(h)
}

var faqRe = regexp.MustCompile(`(?s)<details>\s*<summary>(.*?)</summary>(.*?)</details>`)

func (s *site) structured(m meta, p, content string) string {
	author := map[string]any{"@type": "Person", "name": "Stefan Pejcic", "url": "https://github.com/stefanpejcic"}
	graph := []any{map[string]any{
		"@type": "WebSite", "@id": s.abs("/") + "#site", "url": s.abs("/"), "name": "EmailFilter",
		"description": "Self-hosted, open-source email validation API and disposable email checker.",
		"inLanguage":  "en", "publisher": author,
	}}
	if strings.HasPrefix(p, "/docs/") && m.Title != "" {
		graph = append(graph, map[string]any{
			"@type": "TechArticle", "headline": m.Title, "description": m.Description,
			"url": s.abs(p), "image": s.abs(s.ogFor(p)), "inLanguage": "en",
			"author": author, "publisher": author, "isPartOf": map[string]any{"@id": s.abs("/") + "#site"},
			"about": map[string]any{"@type": "SoftwareApplication", "name": "EmailFilter"},
		})
	}
	if p == "/" {
		graph = append(graph, map[string]any{
			"@type":                  "SoftwareApplication",
			"name":                   "EmailFilter",
			"description":            m.Description,
			"url":                    s.abs("/"),
			"applicationCategory":    "DeveloperApplication",
			"applicationSubCategory": "Email validation API",
			"operatingSystem":        "Linux (Docker, amd64 and arm64)",
			"softwareVersion":        s.vars["version"],
			"datePublished":          s.vars["iso-date"],
			"license":                "https://opensource.org/licenses/MIT",
			"isAccessibleForFree":    true,
			"offers":                 map[string]any{"@type": "Offer", "price": "0", "priceCurrency": "USD"},
			"downloadUrl":            s.abs("/download/"),
			"installUrl":             s.abs("/docs/installation/"),
			"codeRepository":         github,
			"programmingLanguage":    "Go",
			"featureList":            "Disposable email detection, MX lookup, SMTP mailbox check, catch-all detection, domain age (RDAP and WHOIS), spam keywords, whitelist and blacklist, reputation, Postfix policy service, bulk list check in the browser",
			"screenshot":             s.abs("/og/og.png"),
			"image":                  s.abs("/og/og.png"),
			"author":                 author,
			"keywords":               "email validation, email verification, disposable email detection, email checker, self-hosted, open source, SMTP check, MX lookup, Postfix",
		})
	} else if m.Title != "" {
		items := []any{map[string]any{"@type": "ListItem", "position": 1, "name": "EmailFilter", "item": s.abs("/")}}
		if strings.HasPrefix(p, "/docs/") && p != "/docs/" {
			items = append(items, map[string]any{"@type": "ListItem", "position": 2, "name": "Documentation", "item": s.abs("/docs/")})
		}
		items = append(items, map[string]any{"@type": "ListItem", "position": len(items) + 1, "name": m.Title, "item": s.abs(p)})
		graph = append(graph, map[string]any{"@type": "BreadcrumbList", "itemListElement": items})
	}
	var faq []any
	for _, f := range faqRe.FindAllStringSubmatch(content, -1) {
		faq = append(faq, map[string]any{
			"@type": "Question", "name": plainText(f[1]),
			"acceptedAnswer": map[string]any{"@type": "Answer", "text": plainText(f[2])},
		})
	}
	if len(faq) > 0 {
		graph = append(graph, map[string]any{"@type": "FAQPage", "mainEntity": faq})
	}
	b, _ := json.Marshal(map[string]any{"@context": "https://schema.org", "@graph": graph})
	return `<script type="application/ld+json">` + strings.ReplaceAll(string(b), "<", `<`) + `</script>`
}

// ---- documentation ----

type doc struct {
	name, slug, title, description, html, group string
}

var (
	md = goldmark.New(
		goldmark.WithExtensions(extension.GFM),
		goldmark.WithParserOptions(parser.WithAutoHeadingID()),
		goldmark.WithRendererOptions(ghtml.WithUnsafe()),
	)
	docLink     = regexp.MustCompile(`href="([^"]+)"`)
	headingRe   = regexp.MustCompile(`(?s)<h([23]) id="([^"]+)">(.*?)</h[23]>`)
	firstH1     = regexp.MustCompile(`(?m)^#\s+(.+)\n+`)
	descComment = regexp.MustCompile(`(?s)<!--\s*description:\s*(.+?)\s*-->\n*`)
	mdLink      = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	sentence    = regexp.MustCompile(`^.+?[.!?](\s|$)`)
)

func docSlug(name string) string {
	if name == "Home" {
		return ""
	}
	return strings.ToLower(name)
}

func docURL(slug string) string {
	if slug == "" {
		return "/docs/"
	}
	return "/docs/" + slug + "/"
}

// docHref turns wiki-style links like (Installation) or
// (Configuration#smtp) into /docs/installation/ and /docs/configuration/#smtp.
func docHref(href string) string {
	if regexp.MustCompile(`^(https?:|mailto:|#|/)`).MatchString(href) {
		return href
	}
	page, hash, _ := strings.Cut(href, "#")
	u := docURL(docSlug(page))
	if hash != "" {
		u += "#" + hash
	}
	return u
}

func (s *site) loadDocs() ([]doc, []string, error) {
	sidebar := s.read("docs/_Sidebar.md")
	var order []string
	group := map[string]string{}
	cur := ""
	for _, line := range strings.Split(sidebar, "\n") {
		line = strings.TrimSpace(line)
		if g := regexp.MustCompile(`^\*\*([^*\[]+)\*\*$`).FindStringSubmatch(line); g != nil {
			cur = g[1]
		}
		if l := regexp.MustCompile(`\]\(([^)#]+)\)`).FindStringSubmatch(line); l != nil {
			order = append(order, l[1])
			group[l[1]] = cur
		}
	}
	entries, err := os.ReadDir(filepath.Join(s.src, "docs"))
	if err != nil {
		return nil, nil, err
	}
	var docs []doc
	for _, e := range entries {
		name := strings.TrimSuffix(e.Name(), ".md")
		if !strings.HasSuffix(e.Name(), ".md") || strings.HasPrefix(name, "_") {
			continue
		}
		if !slices.Contains(order, name) {
			return nil, nil, fmt.Errorf("docs/%s is not in docs/_Sidebar.md", e.Name())
		}
		src := s.fill(s.read("docs/" + e.Name()))
		title := name
		if m := firstH1.FindStringSubmatch(src); m != nil {
			title = strings.TrimSpace(m[1])
		}
		body := descComment.ReplaceAllString(firstH1.ReplaceAllString(src, ""), "")
		description := ""
		if m := descComment.FindStringSubmatch(src); m != nil {
			description = strings.Join(strings.Fields(m[1]), " ")
		} else {
			for _, line := range strings.Split(body, "\n") {
				if line = strings.TrimSpace(line); line != "" && !strings.ContainsAny(line[:1], "#-|`!<>") {
					text := strings.NewReplacer("`", "", "*", "").Replace(mdLink.ReplaceAllString(line, "$1"))
					if m := sentence.FindString(text); m != "" {
						text = strings.TrimSpace(m)
					}
					description = text
					break
				}
			}
		}
		var buf bytes.Buffer
		if err := md.Convert([]byte(body), &buf); err != nil {
			return nil, nil, err
		}
		h := docLink.ReplaceAllStringFunc(buf.String(), func(m string) string {
			return `href="` + docHref(html.UnescapeString(m[6:len(m)-1])) + `"`
		})
		h = strings.ReplaceAll(strings.ReplaceAll(h, "<table>", `<div class="table-wrap"><table>`), "</table>", "</table></div>")
		if name == "Home" {
			title = "Documentation"
		}
		docs = append(docs, doc{name: name, slug: docSlug(name), title: title, description: description, html: h, group: group[name]})
	}
	slices.SortFunc(docs, func(a, b doc) int { return slices.Index(order, a.name) - slices.Index(order, b.name) })
	return docs, strings.Split(sidebar, "\n"), nil
}

func docsNav(sidebar []string, current string) string {
	var b strings.Builder
	open := false
	for _, line := range sidebar {
		line = strings.TrimSpace(line)
		group := regexp.MustCompile(`^\*\*([^*\[]+)\*\*$`).FindStringSubmatch(line)
		item := regexp.MustCompile(`^(?:- |\*\*)\[([^\]]+)\]\(([^)]+)\)`).FindStringSubmatch(line)
		switch {
		case group != nil:
			if open {
				b.WriteString("</div>")
			}
			fmt.Fprintf(&b, `<div class="docs-group"><h2>%s</h2>`, html.EscapeString(group[1]))
			open = true
		case item != nil:
			here := ""
			if item[2] == current {
				here = ` aria-current="page"`
			}
			fmt.Fprintf(&b, `<a href="%s"%s>%s</a>`, docHref(item[2]), here, html.EscapeString(item[1]))
		}
	}
	if open {
		b.WriteString("</div>")
	}
	return `<nav class="docs-nav" aria-label="Documentation">` + b.String() + `</nav>`
}

const (
	iconSep  = `<svg class="icon" viewBox="0 0 16 16" aria-hidden="true"><path d="m6 3.5 4.5 4.5-4.5 4.5"/></svg>`
	iconPrev = `<svg class="icon" viewBox="0 0 16 16" aria-hidden="true"><path d="m10 3.5-4.5 4.5 4.5 4.5"/></svg>`
	iconNext = iconSep
)

func (s *site) docs() error {
	docs, sidebar, err := s.loadDocs()
	if err != nil {
		return err
	}
	type searchEntry struct {
		URL      string              `json:"url"`
		Title    string              `json:"title"`
		Headings []map[string]string `json:"headings"`
		Text     string              `json:"text"`
	}
	var index []searchEntry
	for i, d := range docs {
		p := docURL(d.slug)
		var toc strings.Builder
		var heads []map[string]string
		h2 := 0
		for _, h := range headingRe.FindAllStringSubmatch(d.html, -1) {
			t := plainText(h[3])
			heads = append(heads, map[string]string{"id": h[2], "text": t})
			fmt.Fprintf(&toc, `<a href="#%s" class="l%s">%s</a>`, h[2], h[1], html.EscapeString(t))
			if h[1] == "2" {
				h2++
			}
		}
		tocHTML, hasTOC := "", ""
		if h2 >= 3 {
			tocHTML = `<nav class="doc-toc" aria-label="On this page"><h2>On this page</h2>` + toc.String() + `</nav>`
			hasTOC = " has-toc"
		}
		pager := `<nav class="doc-pager" aria-label="Previous and next page">`
		if i > 0 {
			pager += fmt.Sprintf(`<a class="prev" href="%s">%s<span><small>Previous</small>%s</span></a>`, docURL(docs[i-1].slug), iconPrev, html.EscapeString(docs[i-1].title))
		} else {
			pager += "<span></span>"
		}
		if i+1 < len(docs) {
			pager += fmt.Sprintf(`<a class="next" href="%s"><span><small>Next</small>%s</span>%s</a>`, docURL(docs[i+1].slug), html.EscapeString(docs[i+1].title), iconNext)
		}
		pager += "</nav>"
		crumbs := `<nav class="crumbs" aria-label="Breadcrumb"><a href="/">Home</a>` + iconSep
		if d.slug == "" {
			crumbs += `<span aria-current="page">Documentation</span></nav>`
		} else {
			crumbs += `<a href="/docs/">Documentation</a>` + iconSep
			if d.group != "" {
				crumbs += "<span>" + html.EscapeString(d.group) + "</span>" + iconSep
			}
			crumbs += `<span aria-current="page">` + html.EscapeString(d.title) + "</span></nav>"
		}
		content := fmt.Sprintf(`<header class="page-head"><div class="wrap"><h1>%s</h1>%s</div></header>
<div class="section docs-section"><div class="wrap docs%s">
<div class="docs-side">
<div class="docs-search" data-docs-search><svg class="icon" viewBox="0 0 16 16" aria-hidden="true"><circle cx="7" cy="7" r="4.5"/><path d="m13.5 13.5-3.3-3.3"/></svg><input type="search" placeholder="Search the docs" aria-label="Search the documentation" autocomplete="off"><div class="docs-results" hidden></div></div>
%s
</div>
<article class="prose doc">
%s
%s
<p class="fine doc-edit"><a href="%s/edit/main/site/docs/%s.md">Edit this page on GitHub</a></p>
</article>
%s
</div></div>`, html.EscapeString(d.title), crumbs, hasTOC, docsNav(sidebar, d.name), d.html, pager, github, d.name, tocHTML)
		m := meta{Title: d.title, Description: d.description, Nav: "docs"}
		if err := s.render(p, m, content, ""); err != nil {
			return err
		}
		s.urls = append(s.urls, s.abs(p))
		s.llms = append(s.llms, llmsPage{p, "Docs: " + d.title, d.description, plainText(d.html)})
		txt := strings.Join(strings.Fields(plainText(d.html)), " ")
		if len(txt) > 4000 {
			txt = txt[:4000]
		}
		index = append(index, searchEntry{URL: s.base + strings.TrimPrefix(p, "/"), Title: d.title, Headings: heads, Text: txt})
	}
	b, err := json.Marshal(index)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.out, "docs", "search.json"), b, 0o600)
}

// ---- domain lists ----

type domainList struct {
	slug, file, name, title, lede, source string
}

func (s *site) domainLists() error {
	lists := []domainList{
		{
			slug: "disposable-email-domains", file: filepath.Join(s.repo, "lists", "disposable_domains.txt"),
			name: "disposable", title: "Disposable email domains",
			lede:   "Temporary and throwaway email domains, updated every day. Their subdomains are flagged too.",
			source: "https://github.com/stefanpejcic/disposable-email-domains",
		},
		{
			slug: "generic-email-domains", file: filepath.Join(s.src, "data", "generic_domains.txt"),
			name: "generic", title: "Generic email domains",
			lede:   "Large free email providers such as Gmail, Outlook and Yahoo: long-lived personal mailboxes rather than company addresses.",
			source: "https://github.com/stefanpejcic/generic-email-domains",
		},
	}
	for _, l := range lists {
		raw, err := os.ReadFile(l.file)
		if err != nil {
			return err
		}
		var domains []string
		for _, d := range strings.Split(string(raw), "\n") {
			if d = strings.TrimSpace(d); d != "" && d[0] != '#' {
				domains = append(domains, d)
			}
		}
		slices.Sort(domains)
		domains = slices.Compact(domains)
		pages := (len(domains) + domainsPage - 1) / domainsPage
		for n := 1; n <= pages; n++ {
			chunk := domains[(n-1)*domainsPage : min(n*domainsPage, len(domains))]
			if err := s.domainListPage(l, lists, domains, chunk, n, pages); err != nil {
				return err
			}
		}
		// the full list, for the search box and for download
		if err := os.MkdirAll(filepath.Join(s.out, "lists"), 0o750); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(s.out, "lists", l.name+"_domains.txt"), []byte(strings.Join(domains, "\n")+"\n"), 0o600); err != nil {
			return err
		}
	}
	return nil
}

func (s *site) domainListPage(l domainList, all []domainList, domains, chunk []string, n, pages int) error {
	p := "/" + l.slug + "/"
	if n > 1 {
		p += "page/" + strconv.Itoa(n) + "/"
	}
	var b strings.Builder
	var tabs strings.Builder
	for _, o := range all {
		cur := ""
		if o.slug == l.slug {
			cur = ` aria-current="page"`
		}
		fmt.Fprintf(&tabs, `<a href="/%s/"%s>%s</a>`, o.slug, cur, strings.TrimSuffix(o.title, " email domains"))
	}
	first := (n-1)*domainsPage + 1
	fmt.Fprintf(&b, `<header class="page-head"><div class="wrap"><h1>%s</h1><p class="lede">%s</p></div></header>
<div class="tabs-line"><nav class="tabs" aria-label="Domain lists">%s</nav></div>
<div class="section"><div class="wrap">
<div class="domain-tools">
<form class="domain-search" data-domain-search data-list="/lists/%s_domains.txt" role="search">
<svg class="icon" viewBox="0 0 16 16" aria-hidden="true"><circle cx="7" cy="7" r="4.5"/><path d="m13.5 13.5-3.3-3.3"/></svg>
<label class="sr-only" for="domain-q">Check a domain</label>
<input id="domain-q" type="search" placeholder="Check a domain, like mailinator.com" spellcheck="false" autocomplete="off">
<button class="btn btn-small" type="submit">Check</button>
</form>
<p class="domain-answer" aria-live="polite" hidden></p>
<p class="domain-meta">%s domains, showing %s to %s · <a href="/lists/%s_domains.txt" download>Download the list</a> · <a href="%s">Source</a></p>
</div>
<ul class="domain-grid">`, html.EscapeString(l.title), html.EscapeString(l.lede), tabs.String(), l.name,
		thousands(len(domains)), thousands(first), thousands(first+len(chunk)-1), l.name, l.source)
	for _, d := range chunk {
		fmt.Fprintf(&b, `<li><a href="/domain/?name=%s">%s</a></li>`, url.QueryEscape(d), html.EscapeString(d))
	}
	b.WriteString("</ul>")
	if pages > 1 {
		b.WriteString(pagination("/"+l.slug+"/", n, pages))
	}
	b.WriteString("</div></div>")
	title := l.title
	desc := fmt.Sprintf("List of %s %s: %s", thousands(len(domains)), strings.ToLower(l.title), l.lede)
	if n > 1 {
		title = fmt.Sprintf("%s, page %d", l.title, n)
		desc = fmt.Sprintf("%s, page %d of %d: domains %s to %s of %s.", l.title, n, pages, thousands(first), thousands(first+len(chunk)-1), thousands(len(domains)))
	}
	if len(desc) > 160 {
		desc = desc[:157]
		desc = desc[:strings.LastIndexByte(desc, ' ')] + "…"
	}
	if err := s.render(p, meta{Title: title, Description: desc, Nav: "lists"}, b.String(), ""); err != nil {
		return err
	}
	s.urls = append(s.urls, s.abs(p))
	if n == 1 {
		s.llms = append(s.llms, llmsPage{p, title, desc, l.lede})
	}
	return nil
}

func pagination(prefix string, n, pages int) string {
	href := func(i int) string {
		if i == 1 {
			return prefix
		}
		return prefix + "page/" + strconv.Itoa(i) + "/"
	}
	var b strings.Builder
	b.WriteString(`<nav class="pager" aria-label="Pages">`)
	if n > 1 {
		fmt.Fprintf(&b, `<a href="%s" rel="prev">%s Previous</a>`, href(n-1), iconPrev)
	}
	shown := map[int]bool{1: true, pages: true}
	for i := n - 2; i <= n+2; i++ {
		if i >= 1 && i <= pages {
			shown[i] = true
		}
	}
	last := 0
	for i := 1; i <= pages; i++ {
		if !shown[i] {
			continue
		}
		if last != 0 && i > last+1 {
			b.WriteString(`<span class="gap">…</span>`)
		}
		if i == n {
			fmt.Fprintf(&b, `<span aria-current="page">%d</span>`, i)
		} else {
			fmt.Fprintf(&b, `<a href="%s">%d</a>`, href(i), i)
		}
		last = i
	}
	if n < pages {
		fmt.Fprintf(&b, `<a href="%s" rel="next">Next %s</a>`, href(n+1), iconNext)
	}
	b.WriteString("</nav>")
	return b.String()
}

// ---- sitemap, robots, llms.txt, security.txt ----

func (s *site) extras() error {
	write := func(name, content string) error {
		file := filepath.Join(s.out, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
			return err
		}
		return os.WriteFile(file, []byte(content), 0o600)
	}
	var sm strings.Builder
	sm.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<urlset xmlns=\"http://www.sitemaps.org/schemas/sitemap/0.9\">\n")
	for _, u := range s.urls {
		fmt.Fprintf(&sm, "  <url><loc>%s</loc></url>\n", u)
	}
	sm.WriteString("</urlset>\n")

	var pagesList, full strings.Builder
	for _, p := range s.llms {
		fmt.Fprintf(&pagesList, "- [%s](%s): %s\n", p.title, s.abs(p.path), p.description)
		fmt.Fprintf(&full, "# %s\n\nURL: %s\n\n%s\n\n---\n\n", p.title, s.abs(p.path), p.body)
	}
	llms := fmt.Sprintf(`# EmailFilter

> EmailFilter is a free, open-source, self-hosted email validation API written in Go. It scores an email address from 0 to 100 using syntax, a list of %s disposable email domains, MX records, an SMTP mailbox check, catch-all detection, domain age (RDAP and WHOIS), spam keywords, a whitelist and blacklist, and domain reputation. It runs as one container of about 5 MB with no database and no third-party API. Current release: %s. License: MIT.

EmailFilter is a self-hosted alternative to email verification services such as ZeroBounce, NeverBounce and Kickbox. It includes a Postfix policy service for Postfix and Proxmox Mail Gateway, and a script for Exim. A browser demo runs the same Go code compiled to WebAssembly.

## Pages

%s
## Links

- [Source code](%s): Go, MIT license
- [Releases](%s/releases): container images at ghcr.io/stefanpejcic/emailfilter

## Optional

- [Full text of this site](%s)
`, s.vars["disposable-count"], s.vars["version"], pagesList.String(), github, github, s.abs("/llms-full.txt"))

	security := strings.Join([]string{
		"Contact: " + github + "/security/advisories/new",
		"Expires: " + time.Now().UTC().AddDate(1, 0, 0).Format(time.RFC3339),
		"Policy: " + github + "/security/policy",
		"Preferred-Languages: en, sr",
		"Canonical: " + s.abs("/.well-known/security.txt"),
	}, "\n") + "\n"

	files := map[string]string{
		"sitemap.xml":              sm.String(),
		"robots.txt":               "User-agent: *\nAllow: /\nSitemap: " + s.abs("/sitemap.xml") + "\n",
		"llms.txt":                 llms,
		"llms-full.txt":            full.String(),
		".well-known/security.txt": security,
		".nojekyll":                "",
	}
	for name, content := range files {
		if err := write(name, content); err != nil {
			return err
		}
	}
	return nil
}

func copyDir(from, to string) error {
	return filepath.WalkDir(from, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, file)
		target := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o600)
	})
}

// ---- check ----

var (
	attrURL  = regexp.MustCompile(`\s(href|src)="([^"]+)"`)
	idAttr   = regexp.MustCompile(`\sid="([^"]+)"`)
	descMeta = regexp.MustCompile(`<meta name="description" content="([^"]*)"`)
	titleTag = regexp.MustCompile(`<title>[^<]+</title>`)
	h1Tag    = regexp.MustCompile(`<h1[\s>]`)
	// files made after the site build, by scripts/build-site.sh
	lateFiles = []string{"emailfilter.wasm", "wasm_exec.js", "rdap-dns.json", "lists/disposable_domains.txt", "lists/blacklisted_domains.txt", "lists/whitelisted_domains.txt", "lists/spam_keywords.txt"}
)

// check makes sure every internal link, anchor and asset resolves and
// every page has a title, one h1 and a usable description.
func (s *site) check() []string {
	var htmlFiles []string
	_ = filepath.WalkDir(s.out, func(file string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(file, ".html") {
			htmlFiles = append(htmlFiles, file)
		}
		return nil
	})
	ids := map[string]map[string]bool{}
	pages := map[string]string{}
	for _, f := range htmlFiles {
		b, _ := os.ReadFile(f)
		pages[f] = string(b)
		ids[f] = map[string]bool{}
		for _, m := range idAttr.FindAllStringSubmatch(string(b), -1) {
			ids[f][m[1]] = true
		}
	}
	exists := func(file string) bool {
		rel, _ := filepath.Rel(s.out, file)
		if slices.Contains(lateFiles, filepath.ToSlash(rel)) {
			return true
		}
		_, err := os.Stat(file)
		return err == nil
	}
	var problems []string
	for _, f := range htmlFiles {
		page := pages[f]
		rel, _ := filepath.Rel(s.out, f)
		note := func(format string, a ...any) {
			problems = append(problems, "/"+filepath.ToSlash(rel)+": "+fmt.Sprintf(format, a...))
		}
		if og := regexp.MustCompile(`<meta property="og:image" content="([^"]+)"`).FindStringSubmatch(page); og == nil {
			note("no og:image")
		} else if rel, ok := strings.CutPrefix(og[1], s.origin+s.base); !ok {
			note("og:image outside the site: %s", og[1])
		} else if _, err := os.Stat(filepath.Join(s.out, filepath.FromSlash(rel))); err != nil {
			note("og:image points nowhere: %s", og[1])
		}
		if m := placeholder.FindString(page); m != "" {
			note("placeholder left: %s", m)
		}
		if !titleTag.MatchString(page) {
			note("no title")
		}
		if n := len(h1Tag.FindAllString(page, -1)); n != 1 {
			note("%d h1 elements", n)
		}
		if !strings.HasSuffix(f, "404.html") && !strings.Contains(rel, "domain"+string(filepath.Separator)) {
			d := html.UnescapeString(descMeta.FindStringSubmatch(page + `<meta name="description" content="">`)[1])
			if n := len([]rune(d)); n < 50 || n > 160 || strings.HasSuffix(d, ":") {
				note("weak description (%d characters, want 50 to 160): %q", n, d)
			}
		}
		for _, m := range attrURL.FindAllStringSubmatch(page, -1) {
			u := m[2]
			if regexp.MustCompile(`^(https?:|mailto:|data:|#$)`).MatchString(u) {
				continue
			}
			target, hash, _ := strings.Cut(u, "#")
			target, _, _ = strings.Cut(target, "?")
			var file string
			switch {
			case target == "":
				file = f
			case strings.HasPrefix(target, s.base):
				file = filepath.Join(s.out, filepath.FromSlash(strings.TrimPrefix(target, s.base)))
			case strings.HasPrefix(target, "/"):
				note("%s %s is outside %s", m[1], u, s.base)
				continue
			default:
				file = filepath.Join(filepath.Dir(f), filepath.FromSlash(target))
			}
			if st, err := os.Stat(file); err == nil && st.IsDir() {
				file = filepath.Join(file, "index.html")
			}
			if !exists(file) {
				note("%s points nowhere: %s", m[1], u)
				continue
			}
			if hash != "" && strings.HasSuffix(file, ".html") && !ids[file][hash] {
				note("no #%s on %s", hash, path.Clean(target))
			}
		}
	}
	for _, extra := range []string{"robots.txt", "sitemap.xml", "llms.txt", "llms-full.txt", ".well-known/security.txt", "docs/search.json"} {
		if _, err := os.Stat(filepath.Join(s.out, extra)); errors.Is(err, fs.ErrNotExist) {
			problems = append(problems, "missing /"+extra)
		}
	}
	return problems
}
