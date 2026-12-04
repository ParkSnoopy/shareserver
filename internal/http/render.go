package httpx

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"os"
	"path/filepath"
	"shareserver/internal/share"
	"shareserver/internal/upload"
	"strings"
	"time"
)

// human formats byte counts for terminal-styled admin pages.
func human(n int64) string { return fmt.Sprintf("%.1f MiB", float64(n)/1024/1024) }

// setupTemplates builds the template tree with format helpers and stores it on
// the app. Called once during router construction; all render calls share the
// parsed tree. staticURL gives the versioned URL of a static file.
func setupTemplates(tz *time.Location, staticURL func(string) string) *template.Template {
	loadCatalogs()
	dir := templateDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		panic(err)
	}
	defer func() { _ = root.Close() }()
	body, err := root.ReadFile("village-art.json")
	if err != nil {
		panic(err)
	}
	var artwork map[string]string
	if err := json.Unmarshal(body, &artwork); err != nil {
		panic(err)
	}
	funcs := template.FuncMap{
		"csrf":   func() string { return "" },
		"static": staticURL,
		"art": func(name string) (template.HTML, error) {
			if svg := artwork[name]; svg != "" {
				// #nosec G203 -- Only checked-in SVG from the artwork generator is used.
				return template.HTML(svg), nil
			}
			return "", fmt.Errorf("missing village artwork: %s", name)
		},
		"tabArt": func(tab, section string) string {
			if tab == section {
				return tab + "-on"
			}
			return tab + "-off"
		},
		// Biome parses a doctype only at the start of a file, and base.html
		// must start with {{define}}, so the doctype is emitted from here.
		"doctype": func() template.HTML { return "<!doctype html>" },
		"short": func(s string) string {
			if len(s) > 8 {
				return s[:8]
			}
			return s
		},
		"mb": func(n int64) string { return human(n) },
		"fmtTime": func(s string) string {
			t, err := time.Parse(time.RFC3339Nano, s)
			if err != nil {
				return s
			}
			return t.In(tz).Format("2006-01-02 15:04:05")
		},
	}
	t := template.Must(template.New("").Funcs(funcs).ParseGlob(filepath.Join(dir, "*.html")))
	return template.Must(t.ParseGlob(filepath.Join(dir, "admin", "*.html")))
}

type pageContext struct {
	Title    string
	CSRF     string
	Admin    bool
	Language string
	Section  string
	// Assets is the space-separated versioned URL list for prefetch.js and
	// the catalog URLs for i18n.js.
	Assets string
}

type errorPage struct {
	pageContext
	StatusCode      int
	Message         string
	MessageKey      string
	RedirectSeconds int
}

type uploadPageData struct {
	pageContext
	Max                  int64
	MaxAdminMessageBytes int
}

type archivePageData struct {
	pageContext
	Share       share.Share
	Selected    bool
	Status      string
	Expired     bool
	Archives    []share.Share
	PrivateMode bool
}

type apiPageData struct {
	pageContext
	Archives []share.Share
}

type adminDashboardPage struct {
	pageContext
	Used, Cap               int64
	Active, Expired, Purged int
}

type adminLoginPageData struct {
	pageContext
	MessageKey string
}

type adminSharesPage struct {
	pageContext
	Shares       []share.Share
	DeleteResult string
	Removed      string
	Failed       string
}

func (h *Handler) pageContext(r *http.Request, title string) pageContext {
	session := CurrentSession(r)
	language := "ko"
	if cookie, err := r.Cookie("shareserver_lang"); err == nil && (cookie.Value == "en" || cookie.Value == "ko") {
		language = cookie.Value
	}
	section := "error"
	switch path := r.URL.Path; {
	case strings.HasPrefix(path, "/admin"):
		section = "admin"
	case strings.HasPrefix(path, "/api/"):
		section = "api"
	case path == "/upload":
		section = "upload"
	case path == "/" || strings.HasPrefix(path, "/s/"):
		section = "archive"
	}
	return pageContext{Title: title, CSRF: session.CSRF, Admin: session.AdminID > 0, Language: language, Section: section, Assets: h.SiteAssets}
}

func (h *Handler) renderTemplate(w http.ResponseWriter, status int, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if status != http.StatusOK {
		w.WriteHeader(status)
	}
	if err := h.A.T.ExecuteTemplate(w, name, data); err != nil {
		http.Error(w, err.Error(), 500)
	}
}

func (h *Handler) renderErrorPage(w http.ResponseWriter, r *http.Request, status int, message, messageKey string, redirectSeconds int) {
	context := h.pageContext(r, fmt.Sprint(status))
	if messageKey != "" {
		message = context.T(messageKey)
	}
	h.renderTemplate(w, status, "error.html", errorPage{
		pageContext: context,
		StatusCode:  status, Message: message, MessageKey: messageKey, RedirectSeconds: redirectSeconds,
	})
}

func (h *Handler) renderUploadPage(w http.ResponseWriter, r *http.Request) {
	context := h.pageContext(r, "")
	context.Title = strings.TrimPrefix(context.T("upload.title"), "# ")
	h.renderTemplate(w, http.StatusOK, "upload.html", uploadPageData{
		pageContext:          context,
		Max:                  h.A.C.MaxUploadBytes,
		MaxAdminMessageBytes: upload.MaxAdminMessageBytes,
	})
}

func (h *Handler) renderArchivePage(w http.ResponseWriter, r *http.Request, data archivePageData) {
	data.pageContext = h.pageContext(r, data.Share.Title)
	if data.Title == "" {
		data.Title = strings.TrimPrefix(data.T("share.sharesTitle"), "# ")
	}
	h.renderTemplate(w, http.StatusOK, "share.html", data)
}

func (h *Handler) renderAPIPage(w http.ResponseWriter, r *http.Request, data apiPageData) {
	data.pageContext = h.pageContext(r, "API")
	h.renderTemplate(w, http.StatusOK, "api.html", data)
}

func (h *Handler) renderAdminLoginPage(w http.ResponseWriter, r *http.Request, status int, messageKey string) {
	context := h.pageContext(r, "")
	context.Title = strings.TrimPrefix(context.T("admin.loginTitle"), "# ")
	h.renderTemplate(w, status, "admin_login.html", adminLoginPageData{
		pageContext: context,
		MessageKey:  messageKey,
	})
}

func (h *Handler) renderAdminDashboardPage(w http.ResponseWriter, r *http.Request, data adminDashboardPage) {
	data.pageContext = h.pageContext(r, "Admin")
	data.Title = strings.TrimPrefix(data.T("admin.title"), "# ")
	h.renderTemplate(w, http.StatusOK, "admin_dashboard.html", data)
}

func (h *Handler) renderAdminSharesPage(w http.ResponseWriter, r *http.Request, data adminSharesPage) {
	data.pageContext = h.pageContext(r, "Shares")
	data.Title = strings.TrimPrefix(data.T("admin.sharesTitle"), "# ")
	h.renderTemplate(w, http.StatusOK, "admin_shares.html", data)
}

// templateDir finds web/templates from repo root or package test working directories.
func templateDir() string {
	dir, err := os.Getwd()
	if err != nil {
		return filepath.Join("web", "templates")
	}
	for {
		path := filepath.Join(dir, "web", "templates")
		pattern := filepath.Join(path, "*.html")
		if matches, _ := filepath.Glob(pattern); len(matches) > 0 {
			return path
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return filepath.Join("web", "templates")
		}
		dir = parent
	}
}
