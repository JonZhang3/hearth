package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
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

// The way of a plugin from the editor to the app: users get exactly what was
// published, and nothing that is still being edited.
func TestPublishedCatalogReachesTheApp(t *testing.T) {
	db, key := testDatabase(t), testKey(t)
	service := httptest.NewServer((&server{db: db}).handler())
	defer service.Close()
	fetch := func(tag string) (int, string, plugincatalog.Catalog) {
		t.Helper()
		request, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, service.URL+"/v1/plugin-catalog", nil)
		request.Header.Set("If-None-Match", tag)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = response.Body.Close() }()
		if response.StatusCode != http.StatusOK {
			return response.StatusCode, response.Header.Get("ETag"), plugincatalog.Catalog{}
		}
		var signed plugincatalog.Signed
		if err := json.NewDecoder(response.Body).Decode(&signed); err != nil {
			t.Fatal(err)
		}
		catalog, err := signed.Open(key.Public().(ed25519.PublicKey))
		if err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, response.Header.Get("ETag"), catalog
	}
	publish := func() string {
		t.Helper()
		var out bytes.Buffer
		if err := publishCatalog(t.Context(), db, &out, key, false); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}

	file, err := os.ReadFile("testdata/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := importCatalog(t.Context(), db, bytes.NewReader(file)); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := fetch(""); status != http.StatusNotFound {
		t.Fatalf("plugins were served before they were published: %d", status)
	}
	publish()
	_, tag, first := fetch("")
	if first.Revision != 1 || len(first.Plugins) != 3 {
		t.Fatalf("got revision %d with %d plugins", first.Revision, len(first.Plugins))
	}
	// What was imported comes out unchanged, addresses and limits included.
	var exported bytes.Buffer
	if err := exportCatalog(t.Context(), db, &exported); err != nil {
		t.Fatal(err)
	}
	if want, _ := plugincatalog.Decode(bytes.NewReader(file)); !sameJSON(want.Plugins, first.Plugins) || !sameJSON(want.Categories, first.Categories) {
		t.Fatal("the published catalog differs from the imported one")
	}
	for _, known := range []string{tag, "W/" + tag} { // A proxy may weaken it.
		if status, _, _ := fetch(known); status != http.StatusNotModified {
			t.Fatalf("an app that is up to date got %d", status)
		}
	}

	// Import what was exported, with a plugin withdrawn.
	edited := bytes.Replace(exported.Bytes(), []byte(`"id": "github",`), []byte(`"id": "github", "withdrawn": true,`), 1)
	if err := importCatalog(t.Context(), db, bytes.NewReader(edited)); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := fetch(tag); status != http.StatusNotModified {
		t.Fatal("an edit reached the app before it was published")
	}
	if out := publish(); !strings.Contains(out, "withdraw github") {
		t.Fatalf("the change was not shown: %s", out)
	}
	if _, _, second := fetch(tag); second.Revision != 2 || len(second.Plugins) != 3 {
		t.Fatalf("got revision %d with %d plugins", second.Revision, len(second.Plugins))
	}
	if out := publish(); !strings.Contains(out, "Revision 2 is up to date") {
		t.Fatalf("nothing changed, but: %s", out)
	}
}

// Mistakes that would send sign-ins astray, lift a limit or take a plugin from
// its users stop before they reach anyone.
func TestUnsafeCatalogsAreRefused(t *testing.T) {
	db, key := testDatabase(t), testKey(t)
	file, err := os.ReadFile("testdata/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string][2]string{
		"an address without encryption":   {"https://mcp.supabase.com/mcp", "http://mcp.supabase.com/mcp"},
		"a misspelled limit":              {"readOnlyHeaders", "readonlyHeader"},
		"a category that does not exist":  {`"category": "code"`, `"category": "other"`},
		"a sign-in shared by all users":   {"X-MCP-Toolsets", "authorization"},
		"a language without a text":       {`"tagline": "查询`, `"tagline": "", "about": "查询`},
		"an icon that is not a picture":   {"<svg ", "<script "},
		"a sign-in address without HTTPS": {"https://github.com/login/oauth/access_token", "http://github.com/login/oauth/access_token"},
	} {
		changed := strings.Replace(string(file), change[0], change[1], 1)
		if changed == string(file) {
			t.Fatalf("%s: the test data has no %q", name, change[0])
		}
		if err := importCatalog(t.Context(), db, strings.NewReader(changed)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if left, err := editedCatalog(t.Context(), db); err != nil || len(left.Plugins)+len(left.Categories) > 0 {
		t.Fatalf("a refused import left something behind: %v", err)
	}

	if err := importCatalog(t.Context(), db, bytes.NewReader(file)); err != nil {
		t.Fatal(err)
	}
	// Of two people who publish at once, one wins and the other is told.
	errs := make([]error, 2)
	var wait sync.WaitGroup
	for i := range errs {
		wait.Go(func() { errs[i] = publishCatalog(t.Context(), db, io.Discard, key, false) })
	}
	wait.Wait()
	if errs[0] != nil && errs[1] != nil {
		t.Fatal(errs)
	}
	var published int
	if err := db.QueryRow(t.Context(), "SELECT count(*) FROM hearth.plugin_catalogs").Scan(&published); err != nil || published != 1 {
		t.Fatalf("the same catalog was published %d times: %v", published, err)
	}

	if err := publishCatalog(t.Context(), db, io.Discard, testKey(t), false); err == nil {
		t.Fatal("a key that the apps do not trust published a catalog")
	}
	if _, err := db.Exec(t.Context(), "DELETE FROM hearth.plugins WHERE id = 'github'"); err != nil {
		t.Fatal(err)
	}
	if err := publishCatalog(t.Context(), db, io.Discard, key, false); err == nil {
		t.Fatal("a plugin was taken from those who use it")
	}
}
