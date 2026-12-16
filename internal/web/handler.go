// Package web serves Valet's small, phone-friendly browser interface.
package web

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/JackIABishop/valet-mcp/internal/db"
	"github.com/JackIABishop/valet-mcp/internal/fit"
)

//go:embed templates/*.html static/*
var assets embed.FS

type handler struct {
	db        *sql.DB
	templates *template.Template
	mux       *http.ServeMux
	loginHash [sha256.Size]byte
	now       func() time.Time
}

// NewHandler builds the authenticated web interface. It intentionally shares
// VALET_TOKEN with MCP so deployment has one secret to rotate and document.
func NewHandler(conn *sql.DB, token string) (http.Handler, error) {
	if len(strings.TrimSpace(token)) < 24 {
		return nil, fmt.Errorf("token must be at least 24 characters")
	}

	tmpl, err := template.New("pages").Funcs(template.FuncMap{
		"human": human,
		"list":  func(values ...string) []string { return values },
		"deref": func(v *int) int {
			if v == nil {
				return 0
			}
			return *v
		},
	}).ParseFS(assets, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("parse web templates: %w", err)
	}

	sum := sha256.Sum256([]byte("valet web login\x00" + strings.TrimSpace(token)))
	h := &handler{
		db:        conn,
		templates: tmpl,
		mux:       http.NewServeMux(),
		loginHash: sum,
		now:       time.Now,
	}
	h.routes()
	return h, nil
}

func (h *handler) routes() {
	static, _ := fs.Sub(assets, "static")
	h.mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServer(http.FS(static))))
	h.mux.HandleFunc("GET /healthz", h.health)
	h.mux.HandleFunc("GET /login", h.loginPage)
	h.mux.HandleFunc("POST /login", h.login)
	h.mux.HandleFunc("POST /logout", h.logout)
	h.mux.Handle("GET /", h.requireAuth(http.HandlerFunc(h.home)))
	h.mux.Handle("GET /wardrobe", h.requireAuth(http.HandlerFunc(h.wardrobe)))
	h.mux.Handle("GET /log", h.requireAuth(http.HandlerFunc(h.logPage)))
	h.mux.Handle("POST /log", h.requireAuth(http.HandlerFunc(h.logOutfit)))
	h.mux.Handle("GET /rotation", h.requireAuth(http.HandlerFunc(h.rotation)))
	h.mux.Handle("GET /items/{id}/edit", h.requireAuth(http.HandlerFunc(h.editItemPage)))
	h.mux.Handle("POST /items/{id}/edit", h.requireAuth(http.HandlerFunc(h.editItem)))
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' https: data:; style-src 'self'; script-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	h.mux.ServeHTTP(w, r)
}

func (h *handler) health(w http.ResponseWriter, _ *http.Request) {
	if err := h.db.Ping(); err != nil {
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write([]byte("ok\n"))
}

func (h *handler) authenticated(r *http.Request) bool {
	cookie, err := r.Cookie("valet_session")
	if err != nil {
		return false
	}
	return h.sessionActive(r.Context(), cookie.Value)
}

func (h *handler) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.authenticated(r) {
			if r.Method == http.MethodGet {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
			} else {
				http.Error(w, "not found", http.StatusNotFound)
			}
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *handler) loginPage(w http.ResponseWriter, r *http.Request) {
	if h.authenticated(r) {
		http.Redirect(w, r, "/wardrobe", http.StatusSeeOther)
		return
	}
	h.render(w, "login.html", pageData{Title: "Unlock Valet"})
}

func (h *handler) login(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	supplied := strings.TrimSpace(r.FormValue("token"))
	got := sha256.Sum256([]byte("valet web login\x00" + supplied))
	if subtle.ConstantTimeCompare(got[:], h.loginHash[:]) != 1 {
		w.WriteHeader(http.StatusUnauthorized)
		h.render(w, "login.html", pageData{Title: "Unlock Valet", Error: "That token did not match."})
		return
	}
	sessionToken, expires, err := h.createSession(r.Context())
	if err != nil {
		h.renderError(w, http.StatusInternalServerError, "Could not unlock Valet", err, "/login")
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "valet_session",
		Value:    sessionToken,
		Path:     "/",
		Expires:  expires,
		MaxAge:   int(sessionLifetime.Seconds()),
		HttpOnly: true,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
		SameSite: http.SameSiteStrictMode,
	})
	http.Redirect(w, r, "/wardrobe", http.StatusSeeOther)
}

func (h *handler) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie("valet_session"); err == nil {
		if err := h.revokeSession(r.Context(), cookie.Value); err != nil {
			h.renderError(w, http.StatusInternalServerError, "Could not lock Valet", err, "/wardrobe")
			return
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name: "valet_session", Value: "", Path: "/", MaxAge: -1, Expires: time.Unix(1, 0),
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (h *handler) home(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, "/wardrobe", http.StatusSeeOther)
}

type pageData struct {
	Title string
	Page  string
	Error string
}

type wardrobeData struct {
	pageData
	Items      []db.Item
	Categories []string
	Filters    db.ItemFilter
	Status     string
}

func (h *handler) wardrobe(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	status := q.Get("status")
	filter := db.ItemFilter{
		Category:           q.Get("category"),
		ColourTemp:         q.Get("tone"),
		Formality:          q.Get("formality"),
		Season:             q.Get("season"),
		Status:             status,
		IncludeAllStatuses: status == "" || status == "all",
	}
	if filter.IncludeAllStatuses {
		filter.Status = ""
	}

	items, err := db.ListItems(r.Context(), h.db, filter)
	if err != nil {
		h.renderError(w, http.StatusInternalServerError, "Could not load the wardrobe", err, "/wardrobe")
		return
	}
	categories, err := db.Categories(r.Context(), h.db)
	if err != nil {
		h.renderError(w, http.StatusInternalServerError, "Could not load the filters", err, "/wardrobe")
		return
	}
	h.render(w, "wardrobe.html", wardrobeData{
		pageData:   pageData{Title: "Wardrobe", Page: "wardrobe"},
		Items:      items,
		Categories: categories,
		Filters:    filter,
		Status:     defaultString(status, "all"),
	})
}

type roleRow struct {
	Value string
	Label string
}

var outfitRoles = func() []roleRow {
	roles := fit.Roles()
	rows := make([]roleRow, 0, len(roles))
	for _, role := range roles {
		label := human(role)
		if role == "spf" {
			label = "SPF"
		}
		rows = append(rows, roleRow{Value: role, Label: label})
	}
	return rows
}()

type logData struct {
	pageData
	Date       string
	Saved      bool
	Items      []db.Item
	Directions []db.DirectionOption
	Roles      []roleRow
}

func (h *handler) logPage(w http.ResponseWriter, r *http.Request) {
	items, err := db.ListItems(r.Context(), h.db, db.ItemFilter{})
	if err != nil {
		h.renderError(w, http.StatusInternalServerError, "Could not load wardrobe items", err, "/wardrobe")
		return
	}
	directions, err := db.DirectionOptions(r.Context(), h.db)
	if err != nil {
		h.renderError(w, http.StatusInternalServerError, "Could not load fit directions", err, "/wardrobe")
		return
	}
	h.render(w, "log.html", logData{
		pageData:   pageData{Title: "Log an outfit", Page: "log"},
		Date:       h.today(),
		Saved:      r.URL.Query().Get("saved") != "",
		Items:      items,
		Directions: directions,
		Roles:      outfitRoles,
	})
}

func (h *handler) logOutfit(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	wornOn := strings.TrimSpace(r.FormValue("worn_on"))
	if _, err := time.Parse("2006-01-02", wornOn); err != nil {
		h.renderError(w, http.StatusUnprocessableEntity, "Check the date", fmt.Errorf("use a date in YYYY-MM-DD format"), "/log")
		return
	}

	roles := r.Form["role"]
	itemIDs := r.Form["item_id"]
	var items []db.OutfitItem
	for i := 0; i < len(roles) && i < len(itemIDs); i++ {
		if itemIDs[i] == "" {
			continue
		}
		if !fit.KnownRole(roles[i]) {
			h.renderError(w, http.StatusUnprocessableEntity, "Check the outfit", fmt.Errorf("one selected role is invalid"), "/log")
			return
		}
		id, err := strconv.ParseInt(itemIDs[i], 10, 64)
		if err != nil || id <= 0 {
			h.renderError(w, http.StatusUnprocessableEntity, "Check the outfit", fmt.Errorf("one selected item is invalid"), "/log")
			return
		}
		items = append(items, db.OutfitItem{ItemID: id, Role: roles[i]})
	}
	if len(items) == 0 {
		h.renderError(w, http.StatusUnprocessableEntity, "Pick at least one item", fmt.Errorf("a partial outfit is fine, but it needs one piece"), "/log")
		return
	}

	_, _, err := db.LogOutfitFrom(r.Context(), h.db, db.OutfitInput{
		WornOn:     wornOn,
		Title:      strings.TrimSpace(r.FormValue("title")),
		Occasion:   strings.TrimSpace(r.FormValue("occasion")),
		Direction:  strings.TrimSpace(r.FormValue("direction")),
		Notes:      strings.TrimSpace(r.FormValue("notes")),
		Items:      items,
		AddAnother: r.FormValue("add_another") != "",
	}, "app")
	if err != nil {
		h.renderError(w, http.StatusUnprocessableEntity, "Could not save the outfit", err, "/log")
		return
	}
	http.Redirect(w, r, "/log?saved="+url.QueryEscape(wornOn), http.StatusSeeOther)
}

type categoryGroup struct {
	Category string
	Items    []db.Item
}

type rotationData struct {
	pageData
	Threshold      int
	Stale          []categoryGroup
	StaleTotal     int
	NeverWorn      []categoryGroup
	NeverWornTotal int
	Directions     []db.DirectionHealth
}

func (h *handler) rotation(w http.ResponseWriter, r *http.Request) {
	threshold := 180
	if raw := r.URL.Query().Get("days"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 3650 {
			threshold = n
		}
	}
	items, err := db.ListItems(r.Context(), h.db, db.ItemFilter{ThresholdDays: threshold})
	if err != nil {
		h.renderError(w, http.StatusInternalServerError, "Could not load rotation gaps", err, "/wardrobe")
		return
	}
	directions, err := db.ListDirectionHealth(r.Context(), h.db)
	if err != nil {
		h.renderError(w, http.StatusInternalServerError, "Could not load direction health", err, "/wardrobe")
		return
	}

	// Never-worn is reported apart from stale, the same way get_rotation_state
	// splits them. The threshold query matches anything with no last_worn date,
	// so before much history exists the never-logged items outnumber the stale
	// ones many times over and would bury the answer the page exists to give.
	var stale, neverWorn []db.Item
	for _, item := range items {
		if item.NeverWorn {
			neverWorn = append(neverWorn, item)
			continue
		}
		stale = append(stale, item)
	}

	h.render(w, "rotation.html", rotationData{
		pageData:       pageData{Title: "Rotation gaps", Page: "rotation"},
		Threshold:      threshold,
		Stale:          groupByCategory(stale),
		StaleTotal:     len(stale),
		NeverWorn:      groupByCategory(neverWorn),
		NeverWornTotal: len(neverWorn),
		Directions:     directions,
	})
}

// groupByCategory collapses a category-ordered list into headed groups. The
// query already orders by category, so a run-length pass is enough.
func groupByCategory(items []db.Item) []categoryGroup {
	var groups []categoryGroup
	for _, item := range items {
		if len(groups) == 0 || groups[len(groups)-1].Category != item.Category {
			groups = append(groups, categoryGroup{Category: item.Category})
		}
		groups[len(groups)-1].Items = append(groups[len(groups)-1].Items, item)
	}
	return groups
}

type editData struct {
	pageData
	Item       db.EditableItem
	Categories []string
	Saved      bool
}

func (h *handler) editItemPage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	h.renderEdit(w, r, id, r.URL.Query().Get("saved") != "")
}

func (h *handler) renderEdit(w http.ResponseWriter, r *http.Request, id int64, saved bool) {
	item, err := db.GetEditableItem(r.Context(), h.db, id)
	if err != nil {
		h.renderError(w, http.StatusNotFound, "Item not found", err, "/wardrobe")
		return
	}
	categories, err := db.Categories(r.Context(), h.db)
	if err != nil {
		h.renderError(w, http.StatusInternalServerError, "Could not load categories", err, "/wardrobe")
		return
	}
	h.render(w, "edit.html", editData{
		pageData: pageData{Title: "Edit " + item.Name, Page: "wardrobe"},
		Item:     item, Categories: categories, Saved: saved,
	})
}

func (h *handler) editItem(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}

	required := func(name string) (*string, error) {
		v := strings.TrimSpace(r.FormValue(name))
		if v == "" {
			return nil, fmt.Errorf("%s cannot be empty", human(name))
		}
		return &v, nil
	}
	optional := func(name string) *string {
		v := strings.TrimSpace(r.FormValue(name))
		return &v
	}
	name, err := required("name")
	if err != nil {
		h.renderError(w, http.StatusUnprocessableEntity, "Check the item", err, r.URL.Path)
		return
	}
	category, err := required("category")
	if err != nil {
		h.renderError(w, http.StatusUnprocessableEntity, "Check the item", err, r.URL.Path)
		return
	}
	if acquired := strings.TrimSpace(r.FormValue("acquired_on")); acquired != "" {
		if _, err := time.Parse("2006-01-02", acquired); err != nil {
			h.renderError(w, http.StatusUnprocessableEntity, "Check the item", fmt.Errorf("acquired on must be a valid date"), r.URL.Path)
			return
		}
	}

	update := db.ItemUpdate{
		Name: name, Category: category,
		Subcategory: optional("subcategory"), ColourTemp: optional("colour_temp"),
		Colour: optional("colour"), Formality: optional("formality"),
		Season: optional("season"), Status: optional("status"),
		Location: optional("location"), Brand: optional("brand"), Size: optional("size"),
		Notes: optional("notes"), ImageURL: optional("image_url"), AcquiredOn: optional("acquired_on"),
	}
	if update.CooldownDays, update.ClearCooldownDays, err = optionalDays(r.FormValue("cooldown_days")); err != nil {
		h.renderError(w, http.StatusUnprocessableEntity, "Check the item", fmt.Errorf("cooldown: %w", err), r.URL.Path)
		return
	}
	if update.StaleDays, update.ClearStaleDays, err = optionalDays(r.FormValue("stale_days")); err != nil {
		h.renderError(w, http.StatusUnprocessableEntity, "Check the item", fmt.Errorf("stale threshold: %w", err), r.URL.Path)
		return
	}

	if _, err := db.UpdateItemsFrom(r.Context(), h.db, []int64{id}, update, "app"); err != nil {
		h.renderError(w, http.StatusUnprocessableEntity, "Could not update the item", err, r.URL.Path)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/items/%d/edit?saved=1", id), http.StatusSeeOther)
}

func optionalDays(raw string) (*int, bool, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, true, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || n > 3650 {
		return nil, false, fmt.Errorf("use a whole number from 0 to 3650, or leave blank for the category default")
	}
	return &n, false, nil
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func (h *handler) today() string {
	loc, err := time.LoadLocation("Europe/London")
	if err != nil {
		loc = time.UTC
	}
	return h.now().In(loc).Format("2006-01-02")
}

func (h *handler) render(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := h.templates.ExecuteTemplate(w, name, data); err != nil {
		http.Error(w, "could not render page", http.StatusInternalServerError)
	}
}

func (h *handler) renderError(w http.ResponseWriter, status int, title string, err error, back string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	h.render(w, "error.html", struct {
		pageData
		Message string
		Back    string
	}{pageData: pageData{Title: title}, Message: err.Error(), Back: back})
}

func human(s string) string {
	s = strings.ReplaceAll(s, "_", " ")
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func defaultString(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
