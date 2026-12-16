package web

import (
	"crypto/sha256"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/JackIABishop/valet-mcp/internal/db"
	"github.com/JackIABishop/valet-mcp/internal/fit"
)

const testToken = "12345678901234567890123456789012"

func webTest(t *testing.T) (*sql.DB, *handler, *http.Cookie) {
	t.Helper()
	conn, err := db.Open(filepath.Join(t.TempDir(), "web.db"))
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(func() { conn.Close() })

	webHandler, err := NewHandler(conn, testToken)
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	h := webHandler.(*handler)
	return conn, h, loginForTest(t, h)
}

func loginForTest(t *testing.T, h http.Handler) *http.Cookie {
	t.Helper()
	form := url.Values{"token": {testToken}}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("login status = %d, want 303: %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("login did not set a session cookie")
	}
	return cookies[0]
}

func authenticatedRequest(t *testing.T, h http.Handler, cookie *http.Cookie, method, target string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	var body *strings.Reader
	if form == nil {
		body = strings.NewReader("")
	} else {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, target, body)
	req.AddCookie(cookie)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func addWebItem(t *testing.T, conn *sql.DB, name, category string) int64 {
	t.Helper()
	id, err := db.AddItem(t.Context(), conn, db.NewItem{Name: name, Category: category})
	if err != nil {
		t.Fatalf("add item %q: %v", name, err)
	}
	return id
}

func TestWardrobeRequiresLoginAndShowsEveryStatusByDefault(t *testing.T) {
	conn, h, cookie := webTest(t)
	addWebItem(t, conn, "Navy merino polo", "top")
	donatedID := addWebItem(t, conn, "Old grey tee", "top")
	if _, err := db.UpdateItems(t.Context(), conn, []int64{donatedID}, db.ItemUpdate{Status: ptr("donated")}); err != nil {
		t.Fatalf("retire item: %v", err)
	}

	unauthorised := httptest.NewRecorder()
	h.ServeHTTP(unauthorised, httptest.NewRequest(http.MethodGet, "/wardrobe", nil))
	if unauthorised.Code != http.StatusSeeOther || unauthorised.Header().Get("Location") != "/login" {
		t.Fatalf("unauthorised response = %d %q", unauthorised.Code, unauthorised.Header().Get("Location"))
	}

	rec := authenticatedRequest(t, h, cookie, http.MethodGet, "/wardrobe", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("wardrobe status = %d: %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{"Navy merino polo", "Old grey tee", "2</strong> items"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("wardrobe page does not contain %q", want)
		}
	}

	filtered := authenticatedRequest(t, h, cookie, http.MethodGet, "/wardrobe?status=active", nil)
	if !strings.Contains(filtered.Body.String(), "Navy merino polo") || strings.Contains(filtered.Body.String(), "Old grey tee") {
		t.Errorf("active filter did not narrow items: %s", filtered.Body.String())
	}
}

func TestLoginCreatesIndependentHashedSessions(t *testing.T) {
	conn, h, first := webTest(t)
	second := loginForTest(t, h)
	if first.Value == second.Value {
		t.Fatal("two logins received the same session token")
	}

	var sessions int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM web_sessions`).Scan(&sessions); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if sessions != 2 {
		t.Fatalf("stored sessions = %d, want 2", sessions)
	}

	hash := sha256.Sum256([]byte(first.Value))
	var matchingHash, matchingToken int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM web_sessions WHERE token_hash = ?`, hash[:]).Scan(&matchingHash); err != nil {
		t.Fatalf("look up hashed session: %v", err)
	}
	if err := conn.QueryRow(`SELECT COUNT(*) FROM web_sessions WHERE token_hash = ?`, []byte(first.Value)).Scan(&matchingToken); err != nil {
		t.Fatalf("look up raw session: %v", err)
	}
	if matchingHash != 1 || matchingToken != 0 {
		t.Errorf("stored hash/raw matches = %d/%d, want 1/0", matchingHash, matchingToken)
	}
}

func TestLogoutRevokesOnlyTheCurrentDevice(t *testing.T) {
	conn, h, first := webTest(t)
	second := loginForTest(t, h)

	logout := authenticatedRequest(t, h, first, http.MethodPost, "/logout", nil)
	if logout.Code != http.StatusSeeOther || logout.Header().Get("Location") != "/login" {
		t.Fatalf("logout response = %d %q", logout.Code, logout.Header().Get("Location"))
	}
	if rec := authenticatedRequest(t, h, first, http.MethodGet, "/wardrobe", nil); rec.Code != http.StatusSeeOther {
		t.Errorf("revoked session status = %d, want 303", rec.Code)
	}
	if rec := authenticatedRequest(t, h, second, http.MethodGet, "/wardrobe", nil); rec.Code != http.StatusOK {
		t.Errorf("other device status = %d, want 200", rec.Code)
	}

	var sessions int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM web_sessions`).Scan(&sessions); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if sessions != 1 {
		t.Errorf("stored sessions after logout = %d, want 1", sessions)
	}
}

func TestExpiredSessionIsRejected(t *testing.T) {
	conn, h, cookie := webTest(t)
	hash := sha256.Sum256([]byte(cookie.Value))
	var expiresAt int64
	if err := conn.QueryRow(`SELECT expires_at FROM web_sessions WHERE token_hash = ?`, hash[:]).Scan(&expiresAt); err != nil {
		t.Fatalf("read session expiry: %v", err)
	}
	h.now = func() time.Time { return time.Unix(expiresAt+1, 0) }

	rec := authenticatedRequest(t, h, cookie, http.MethodGet, "/wardrobe", nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Errorf("expired session response = %d %q, want 303 /login", rec.Code, rec.Header().Get("Location"))
	}
}

func TestLogOutfitAcceptsAPartialBackdatedOutfit(t *testing.T) {
	conn, h, cookie := webTest(t)
	id := addWebItem(t, conn, "Black penny loafers", "footwear")
	form := url.Values{
		"worn_on":  {"2026-08-30"},
		"occasion": {"office"},
		"title":    {"Backfilled shoes"},
		"role":     {"shoes"},
		"item_id":  {"" + strconvFormat(id)},
	}
	rec := authenticatedRequest(t, h, cookie, http.MethodPost, "/log", form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("log status = %d: %s", rec.Code, rec.Body.String())
	}

	var wornOn, role, source string
	if err := conn.QueryRow(`
		SELECT o.worn_on, oi.role
		FROM outfits o
		JOIN outfit_items oi ON oi.outfit_id = o.id`).Scan(&wornOn, &role); err != nil {
		t.Fatalf("read outfit: %v", err)
	}
	if err := conn.QueryRow(`SELECT source FROM change_log WHERE entity_type='outfit'`).Scan(&source); err != nil {
		t.Fatalf("read audit source: %v", err)
	}
	if wornOn != "2026-08-30" || role != "shoes" || source != "app" {
		t.Errorf("saved date/role/source = %q/%q/%q, want 2026-08-30/shoes/app", wornOn, role, source)
	}
}

func TestOutfitRolesMatchRenderer(t *testing.T) {
	want := fit.Roles()
	if len(outfitRoles) != len(want) {
		t.Fatalf("web roles = %d, renderer roles = %d", len(outfitRoles), len(want))
	}
	for i, role := range outfitRoles {
		if role.Value != want[i] {
			t.Errorf("web role %d = %q, want %q", i, role.Value, want[i])
		}
	}
}

func TestLogOutfitRejectsUnknownRole(t *testing.T) {
	conn, h, cookie := webTest(t)
	id := addWebItem(t, conn, "Black penny loafers", "footwear")
	rec := authenticatedRequest(t, h, cookie, http.MethodPost, "/log", url.Values{
		"worn_on": {"2026-08-30"},
		"role":    {"footwear"},
		"item_id": {strconvFormat(id)},
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("log status = %d, want 422: %s", rec.Code, rec.Body.String())
	}

	var count int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM outfits`).Scan(&count); err != nil {
		t.Fatalf("count outfits: %v", err)
	}
	if count != 0 {
		t.Errorf("saved %d outfits with an unknown role, want 0", count)
	}
}

func TestEditItemChangesFieldsAndClearsOverrides(t *testing.T) {
	conn, h, cookie := webTest(t)
	id := addWebItem(t, conn, "Plain tee", "top")
	if _, err := conn.Exec(`UPDATE items SET cooldown_days=5, stale_days=12 WHERE id=?`, id); err != nil {
		t.Fatalf("seed overrides: %v", err)
	}

	form := url.Values{
		"name": {"Cool blue tee"}, "category": {"top"}, "subcategory": {"tee"},
		"colour_temp": {"cool"}, "colour": {"blue"}, "formality": {"casual"},
		"season": {"summer"}, "status": {"active"}, "location": {"storage"},
		"brand": {"Acme"}, "size": {"M"}, "notes": {"Untucked"},
		"image_url": {"https://example.test/tee.jpg"}, "acquired_on": {"2026-01-02"},
		"cooldown_days": {""}, "stale_days": {""},
	}
	rec := authenticatedRequest(t, h, cookie, http.MethodPost, "/items/"+strconvFormat(id)+"/edit", form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("edit status = %d: %s", rec.Code, rec.Body.String())
	}

	var name, location, source string
	var cooldown, stale sql.NullInt64
	if err := conn.QueryRow(`SELECT name, location, cooldown_days, stale_days FROM items WHERE id=?`, id).Scan(&name, &location, &cooldown, &stale); err != nil {
		t.Fatalf("read edited item: %v", err)
	}
	if err := conn.QueryRow(`SELECT source FROM change_log WHERE entity_type='item' AND entity_id=? AND field='name'`, id).Scan(&source); err != nil {
		t.Fatalf("read item audit: %v", err)
	}
	if name != "Cool blue tee" || location != "storage" || cooldown.Valid || stale.Valid || source != "app" {
		t.Errorf("edited item = name %q location %q cooldown %v stale %v source %q", name, location, cooldown, stale, source)
	}
}

func TestRotationGroupsStaleItemsAndShowsDirectionHealth(t *testing.T) {
	conn, h, cookie := webTest(t)
	id := addWebItem(t, conn, "Forgotten black jeans", "bottom")

	direction := seededDirection(t, conn)

	if _, _, err := db.LogOutfit(t.Context(), conn, db.OutfitInput{
		WornOn: "2020-01-01", Direction: direction, Items: []db.OutfitItem{{ItemID: id, Role: "trousers"}},
	}); err != nil {
		t.Fatalf("seed old outfit: %v", err)
	}

	rec := authenticatedRequest(t, h, cookie, http.MethodGet, "/rotation?days=180", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("rotation status = %d: %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{"Forgotten black jeans", direction, "Bottom"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("rotation page does not contain %q", want)
		}
	}
}

// Never-worn and stale are counted and listed apart. Before a fortnight of fits
// exists almost the whole wardrobe is never-worn, and one merged list hides the
// pieces that have actually gone dormant.
func TestRotationSeparatesNeverWornFromStale(t *testing.T) {
	conn, h, cookie := webTest(t)
	stale := addWebItem(t, conn, "Dormant black jeans", "bottom")
	for _, name := range []string{"Unlogged tee", "Unlogged shirt", "Unlogged knit"} {
		addWebItem(t, conn, name, "top")
	}
	if _, _, err := db.LogOutfit(t.Context(), conn, db.OutfitInput{
		WornOn:    "2020-01-01",
		Direction: seededDirection(t, conn),
		Items:     []db.OutfitItem{{ItemID: stale, Role: "trousers"}},
	}); err != nil {
		t.Fatalf("seed old outfit: %v", err)
	}

	rec := authenticatedRequest(t, h, cookie, http.MethodGet, "/rotation?days=180", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("rotation status = %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()

	staleAt := strings.Index(body, "Dormant black jeans")
	neverAt := strings.Index(body, "Never logged")
	if staleAt < 0 || neverAt < 0 {
		t.Fatalf("expected both sections to render (stale %d, never %d)", staleAt, neverAt)
	}
	if staleAt > neverAt {
		t.Error("the one dormant item renders below the never-logged pile; it should lead")
	}

	// The counts are the point: 1 stale and 3 never worn, not 4 of something.
	if !strings.Contains(body, "<strong>1</strong> active items have been worn before") {
		t.Error("stale count is not reported on its own")
	}
	if !strings.Contains(body, "<strong>3</strong> active items have never been recorded") {
		t.Error("never-worn count is not reported on its own")
	}
	if rows := strings.Count(body, "<small>Never logged</small>"); rows != 3 {
		t.Errorf("never-logged rows = %d, want 3", rows)
	}
}

// seededDirection adds a fit direction and returns its name. Directions are
// personal, so a fresh database has none.
func seededDirection(t *testing.T, conn *sql.DB) string {
	t.Helper()
	const name = "Office — Knit and tailored trousers"
	if _, err := db.AddDirection(t.Context(), conn, db.Direction{Name: name, Occasion: "office", TargetPerFortnight: ptrFloat(1.3)}); err != nil &&
		!strings.Contains(err.Error(), "UNIQUE") {
		t.Fatalf("add direction: %v", err)
	}
	return name
}

func ptr(s string) *string          { return &s }
func strconvFormat(id int64) string { return strconv.FormatInt(id, 10) }
func ptrFloat(f float64) *float64   { return &f }

// Ticking "another outfit for this day" must keep the outfit already logged.
func TestLogOutfitCanAddASecondOutfitForTheDay(t *testing.T) {
	conn, h, cookie := webTest(t)
	id := addWebItem(t, conn, "Black penny loafers", "footwear")
	for _, extra := range []string{"", "1"} {
		form := url.Values{
			"worn_on": {"2026-12-16"},
			"role":    {"shoes"},
			"item_id": {strconvFormat(id)},
		}
		if extra != "" {
			form.Set("add_another", extra)
		}
		if rec := authenticatedRequest(t, h, cookie, http.MethodPost, "/log", form); rec.Code != http.StatusSeeOther {
			t.Fatalf("log status = %d: %s", rec.Code, rec.Body.String())
		}
	}
	var n int
	conn.QueryRow(`SELECT count(*) FROM outfits WHERE worn_on = '2026-12-16'`).Scan(&n)
	if n != 2 {
		t.Errorf("got %d outfits for the day, want 2", n)
	}
}
