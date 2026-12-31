package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/JonZhang3/hearth/internal/plugincatalog"
	"github.com/jackc/pgx/v5/pgxpool"
)

// testDatabase returns a new database in the PostgreSQL server that
// HEARTH_TEST_DATABASE_URL names, such as the one in compose.yaml.
func testDatabase(t *testing.T) *pgxpool.Pool {
	address := os.Getenv("HEARTH_TEST_DATABASE_URL")
	if address == "" {
		t.Skip("requires HEARTH_TEST_DATABASE_URL")
	}
	admin, err := pgxpool.New(t.Context(), address)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	name := strings.ToLower(t.Name())
	for _, statement := range []string{"DROP DATABASE IF EXISTS " + name, "CREATE DATABASE " + name} {
		if _, err := admin.Exec(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	own, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	own.Path = "/" + name
	// Two servers that start together must both find a finished schema.
	pools := make([]*pgxpool.Pool, 2)
	errs := make([]error, 2)
	var wait sync.WaitGroup
	for i := range pools {
		wait.Go(func() { pools[i], errs[i] = openDatabase(t.Context(), own.String()) })
	}
	wait.Wait()
	for i := range pools {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		t.Cleanup(pools[i].Close)
	}
	return pools[0]
}

func testKey(t *testing.T) ed25519.PrivateKey {
	dir := t.TempDir()
	if err := writeKeys(dir); err != nil {
		t.Fatal(err)
	}
	if err := writeKeys(dir); err == nil {
		t.Fatal("a second pair replaced the first, which apps in use trust")
	}
	key, err := readKey(filepath.Join(dir, privateKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// testService publishes to a database of its own and asks its server.
type testService struct {
	*testing.T
	db      *pgxpool.Pool
	key     ed25519.PrivateKey
	address string
}

func newTestService(t *testing.T) testService {
	db := testDatabase(t)
	service := httptest.NewServer((&server{db: db}).handler())
	t.Cleanup(service.Close)
	return testService{t, db, testKey(t), service.URL}
}

func (s testService) importFile(catalog string) {
	s.Helper()
	if err := importCatalog(s.Context(), s.db, strings.NewReader(catalog)); err != nil {
		s.Fatal(err)
	}
}

func (s testService) publish() string {
	s.Helper()
	var out bytes.Buffer
	if err := publishCatalog(s.Context(), s.db, &out, s.key, false); err != nil {
		s.Fatal(err)
	}
	return out.String()
}

// get asks for path, as an app that has the answer with this tag.
func (s testService) get(path, tag string) (*http.Response, []byte) {
	s.Helper()
	request, _ := http.NewRequestWithContext(s.Context(), http.MethodGet, s.address+path, nil)
	request.Header.Set("If-None-Match", tag)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		s.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		s.Fatal(err)
	}
	return response, body
}

// list returns the IDs and taglines of one page, and what the next one is after.
func (s testService) list(query string) (ids, taglines []string, next string) {
	s.Helper()
	response, body := s.get("/v1/plugins"+query, "")
	var page plugincatalog.Page
	if err := json.Unmarshal(body, &page); err != nil || response.StatusCode != http.StatusOK {
		s.Fatalf("%s: %s, %v", query, response.Status, err)
	}
	for _, plugin := range page.Plugins {
		ids, taglines = append(ids, plugin.ID), append(taglines, plugin.Tagline)
	}
	return ids, taglines, page.Next
}

// details returns a plugin as the app reads it.
func (s testService) details(id, query string) plugincatalog.Plugin {
	s.Helper()
	response, body := s.get("/v1/plugins/"+id+query, "")
	signature, err := base64.StdEncoding.DecodeString(response.Header.Get(plugincatalog.SignatureHeader))
	if err != nil {
		s.Fatal(err)
	}
	plugin, err := plugincatalog.Open(id, body, signature, s.key.Public().(ed25519.PublicKey))
	if err != nil {
		s.Fatalf("%s: %v", response.Status, err)
	}
	return plugin
}

func readTestCatalog(t *testing.T) string {
	file, err := os.ReadFile("../desktop/internal/plugins/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	return string(file)
}

// replaceOnce fails if the test data no longer has what a test changes.
func replaceOnce(t *testing.T, text, old, next string) string {
	t.Helper()
	if !strings.Contains(text, old) {
		t.Fatalf("the test data has no %q", old)
	}
	return strings.Replace(text, old, next, 1)
}

// The way of a plugin from the editor to the app: users get exactly what was
// published, and nothing that is still being edited.
func TestPublishedPluginsReachTheApp(t *testing.T) {
	s, file := newTestService(t), readTestCatalog(t)
	s.importFile(file)
	if ids, _, _ := s.list(""); len(ids) > 0 {
		t.Fatalf("listed before they were published: %v", ids)
	}
	if response, _ := s.get("/v1/plugins/github", ""); response.StatusCode != http.StatusNotFound {
		t.Fatalf("served before it was published: %s", response.Status)
	}
	s.publish()
	if ids, _, next := s.list(""); !slices.Equal(ids, []string{"github", "cloudflare", "railway", "supabase", "linear", "notion"}) || next != "" {
		t.Fatalf("got %v, then %q", ids, next)
	}
	// What was imported comes out unchanged, addresses and limits included.
	want, err := plugincatalog.Decode(strings.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	for _, draft := range want.Plugins {
		draft.Revision = 1
		if got := s.details(draft.ID, ""); !sameJSON(got, draft.Plugin) {
			t.Fatalf("%s differs from the imported one: %+v", draft.ID, got)
		}
	}
	tags := map[string]string{}
	for _, path := range []string{"/v1/plugins", "/v1/plugins/github", "/v1/plugins/supabase"} {
		response, _ := s.get(path, "")
		tags[path] = response.Header.Get("ETag")
		for _, known := range []string{tags[path], "W/" + tags[path]} { // A proxy may weaken it.
			if response, _ := s.get(path, known); response.StatusCode != http.StatusNotModified {
				t.Fatalf("%s: an app that is up to date got %s", path, response.Status)
			}
		}
	}

	// Import what was exported, with a plugin withdrawn.
	var exported bytes.Buffer
	if err := exportCatalog(t.Context(), s.db, &exported); err != nil {
		t.Fatal(err)
	}
	s.importFile(replaceOnce(t, exported.String(), `"id": "github",`, `"id": "github", "withdrawn": true,`))
	if response, _ := s.get("/v1/plugins", tags["/v1/plugins"]); response.StatusCode != http.StatusNotModified {
		t.Fatal("an edit reached the app before it was published")
	}
	if out := s.publish(); out != "withdraw github\nPublished plugins: 1\n" {
		t.Fatalf("not exactly the change was published: %s", out)
	}
	if response, _ := s.get("/v1/plugins", tags["/v1/plugins"]); response.StatusCode != http.StatusOK {
		t.Fatalf("the list changed, but the app got %s", response.Status)
	}
	if ids, _, _ := s.list(""); !slices.Equal(ids, []string{"cloudflare", "railway", "supabase", "linear", "notion"}) {
		t.Fatalf("got %v", ids)
	}
	// Those who added it still get its details.
	if github := s.details("github", ""); !github.Withdrawn || github.Revision != 2 {
		t.Fatalf("got revision %d, withdrawn %v", github.Revision, github.Withdrawn)
	}
	if response, _ := s.get("/v1/plugins/supabase", tags["/v1/plugins/supabase"]); response.StatusCode != http.StatusNotModified {
		t.Fatal("another plugin changed")
	}
	if out := s.publish(); out != "Published plugins: 0\n" {
		t.Fatalf("nothing changed, but: %s", out)
	}
}

// Each page goes on where the one before it ended, also if the plugin there was
// withdrawn meanwhile.
func TestThePluginListHasPages(t *testing.T) {
	s, file := newTestService(t), readTestCatalog(t)
	catalog, err := plugincatalog.Decode(strings.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	// By group first, then by name whatever its case, then by ID.
	order := []string{"code-1", "code-2", "cloud-1", "cloud-2", "cloud-3"}
	names := map[string]string{"code-1": "Zeta", "code-2": "zeta", "cloud-1": "alpha", "cloud-2": "Beta", "cloud-3": "gamma"}
	template := catalog.Plugins[0]
	catalog.Plugins = nil
	for _, id := range slices.Backward(order) {
		template.ID, template.Name = id, names[id]
		template.Category, _, _ = strings.Cut(id, "-")
		catalog.Plugins = append(catalog.Plugins, template)
	}
	text, err := json.Marshal(catalog)
	if err != nil {
		t.Fatal(err)
	}
	s.importFile(string(text))
	s.publish()

	var got []string
	for next := ""; ; {
		var ids []string
		ids, _, next = s.list("?limit=2&after=" + next)
		got = append(got, ids...)
		if next == "" {
			break
		}
		if len(ids) != 2 {
			t.Fatalf("a page has %d plugins", len(ids))
		}
		if next == "code-2" {
			s.importFile(strings.Replace(string(text), `"id":"code-2",`, `"id":"code-2","withdrawn":true,`, 1))
			s.publish()
		}
	}
	if !slices.Equal(got, order) {
		t.Fatalf("got %v", got)
	}
	for _, query := range []string{"?limit=0", "?limit=101", "?limit=x", "?after=%00"} {
		if response, _ := s.get("/v1/plugins"+query, ""); response.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: got %s", query, response.Status)
		}
	}
	if response, _ := s.get("/v1/plugins/%00", ""); response.StatusCode != http.StatusNotFound {
		t.Errorf("got %s", response.Status)
	}
}

// The app asks in its language, and gets the service's own words where there is
// no translation.
func TestPluginsAnswerInTheLanguageOfTheApp(t *testing.T) {
	s := newTestService(t)
	catalog, err := plugincatalog.Decode(strings.NewReader(readTestCatalog(t)))
	if err != nil {
		t.Fatal(err)
	}
	translate := func(translations map[string]plugincatalog.Text) {
		t.Helper()
		i := slices.IndexFunc(catalog.Plugins, func(draft plugincatalog.Draft) bool { return draft.ID == "github" })
		catalog.Plugins[i].Translations = translations
		text, err := json.Marshal(catalog)
		if err != nil {
			t.Fatal(err)
		}
		s.importFile(string(text))
	}
	translate(nil)
	s.publish()
	english := s.details("github", "")
	response, _ := s.get("/v1/plugins/github?language=zh-CN", "")
	if language := response.Header.Get("Content-Language"); language != "en" {
		t.Fatalf("got %q", language)
	}

	translate(map[string]plugincatalog.Text{"zh-CN": {Tagline: "管理仓库", About: "关于", Examples: []string{"列出仓库"}}})
	if out := s.publish(); out != "change github\nPublished plugins: 1\n" {
		t.Fatalf("got: %s", out)
	}
	response, _ = s.get("/v1/plugins/github?language=zh-CN", response.Header.Get("ETag"))
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Language") != "zh-CN" {
		t.Fatalf("the new translation did not arrive: %s", response.Status)
	}
	chinese := s.details("github", "?language=zh-CN")
	if chinese.Tagline != "管理仓库" || chinese.About != "关于" || chinese.Examples[0] != "列出仓库" || chinese.Endpoint != english.Endpoint {
		t.Fatalf("got %+v", chinese)
	}
	if _, taglines, _ := s.list("?language=zh-CN"); taglines[0] != "管理仓库" || taglines[1] == "" {
		t.Fatalf("got %q", taglines)
	}
	for _, query := range []string{"", "?language=ja", "?language=xx"} {
		if _, taglines, _ := s.list(query); taglines[0] != english.Tagline || s.details("github", query).Tagline != english.Tagline {
			t.Fatalf("%q: got %q", query, taglines[0])
		}
	}
	// An app whose language was changed must not keep the texts it has.
	if other, _ := s.get("/v1/plugins/github", response.Header.Get("ETag")); other.StatusCode != http.StatusOK {
		t.Fatalf("got %s", other.Status)
	}

	// A translation that is taken back is gone.
	translate(nil)
	s.publish()
	if got := s.details("github", "?language=zh-CN"); got.Tagline != english.Tagline || got.Revision != 3 {
		t.Fatalf("got %+v", got)
	}
}

// Mistakes that would send sign-ins astray, lift a limit or take a plugin from
// its users stop before they reach anyone.
func TestUnsafePluginsAreRefused(t *testing.T) {
	s, file := newTestService(t), readTestCatalog(t)
	for name, change := range map[string][2]string{
		"an address without encryption":    {"https://mcp.supabase.com/mcp", "http://mcp.supabase.com/mcp"},
		"read-only access elsewhere":       {"https://mcp.linear.app/mcp/readonly", "https://mcp.example.com/mcp/readonly"},
		"a misspelled limit":               {"readOnlyHeaders", "readonlyHeader"},
		"a category the app does not know": {`"category": "code"`, `"category": "other"`},
		"a sign-in shared by all users":    {"X-MCP-Toolsets", "authorization"},
		"a plugin without a text":          {`"about": "The`, `"about": "", "developer": "The`},
		"an incomplete translation":        {`"ja": {`, `"ja": {}, "zh-CN": {`},
		"a language the app does not have": {`"ja": {`, `"xx": {`},
		"an icon that is not a picture":    {"<svg ", "<script "},
		"a sign-in address without HTTPS":  {`"clientId"`, `"codeUrl": "http://github.com/a", "tokenUrl": "http://github.com/b", "clientId"`},
		"a repository without HTTPS":       {`"https://github.com/cloudflare/skills"`, `"git@github.com:cloudflare/skills.git"`},
		"resources that no app can read":   {`"github-repositories"`, `"github-repos"`},
		"a folder outside the repository":  {`"skills": "skills"`, `"skills": "../skills"`},
	} {
		if err := importCatalog(t.Context(), s.db, strings.NewReader(replaceOnce(t, file, change[0], change[1]))); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if left, err := editedCatalog(t.Context(), s.db); err != nil || len(left.Plugins) > 0 {
		t.Fatalf("a refused import left something behind: %v", err)
	}

	s.importFile(file)
	// Of two people who publish at once, one wins and the other is told.
	errs := make([]error, 2)
	var wait sync.WaitGroup
	for i := range errs {
		wait.Go(func() { errs[i] = publishCatalog(t.Context(), s.db, io.Discard, s.key, false) })
	}
	wait.Wait()
	if errs[0] != nil && errs[1] != nil {
		t.Fatal(errs)
	}
	catalog, err := plugincatalog.Decode(strings.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	var published int
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM hearth.plugins").Scan(&published); err != nil || published != 5*len(catalog.Plugins) {
		t.Fatalf("%d plugins in five languages have %d versions: %v", len(catalog.Plugins), published, err)
	}

	if err := publishCatalog(t.Context(), s.db, io.Discard, testKey(t), false); err == nil {
		t.Fatal("a key that the apps do not trust published plugins")
	}
	if _, err := s.db.Exec(t.Context(), "DELETE FROM hearth.plugin_drafts WHERE id = 'github'"); err != nil {
		t.Fatal(err)
	}
	if err := publishCatalog(t.Context(), s.db, io.Discard, s.key, false); err == nil {
		t.Fatal("a plugin was taken from those who use it")
	}
}
