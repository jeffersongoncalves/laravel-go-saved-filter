package savedfilter_test

import (
	"encoding/json"
	"slices"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	sf "github.com/jeffersongoncalves/laravel-go-saved-filter"
)

func newApp(t *testing.T) *laraveltest.Client {
	t.Helper()
	return laraveltest.New(t, laravel.Options{
		Drivers:  []db.Driver{sqlite.Driver},
		Packages: []laravel.Package{sf.New()},
	}, laraveltest.Env(map[string]string{"DATABASE_URL": "sqlite::memory:"}), laraveltest.RefreshDatabase)
}

func names(filters []sf.SavedFilter) []string {
	out := []string{}
	for _, f := range filters {
		out = append(out, f.Name)
	}
	return out
}

func create(t *testing.T, client *laraveltest.Client, f sf.SavedFilter) sf.SavedFilter {
	t.Helper()
	if err := model.Create(client.Context(), &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestVisibilityAndOneDefaultPerOwner(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	ada, bob := sf.NewOwner("users", 1), sf.NewOwner("users", 2)
	draft := db.NewJSON(map[string]any{"status": map[string]any{"value": "draft"}})

	create(t, client, sf.SavedFilter{Resource: "posts", Name: "Preset", OrderColumn: 1, IsDefault: true})
	create(t, client, sf.SavedFilter{OwnerType: &ada.Kind, OwnerID: &ada.ID, Resource: "posts", Name: "Mine", Filters: &draft, IsDefault: true})
	shared := create(t, client, sf.SavedFilter{OwnerType: &bob.Kind, OwnerID: &bob.ID, Resource: "posts", Name: "Shared", IsPublic: true, IsDefault: true})
	create(t, client, sf.SavedFilter{OwnerType: new("users"), OwnerID: new("2"), Resource: "posts", Name: "Private"})
	create(t, client, sf.SavedFilter{Resource: "posts", Name: "Other tenant", TenantID: new("9")})

	adaSees, err := sf.ForTable("posts", "", ada).Get(ctx)
	if err != nil || !slices.Equal(names(adaSees), []string{"Mine", "Shared", "Preset"}) {
		t.Fatalf("Ada sees %v, %v", names(adaSees), err)
	}
	guestSees, _ := sf.ForTable("posts", "", nil).Get(ctx)
	if !slices.Equal(names(guestSees), []string{"Shared", "Preset"}) {
		t.Errorf("guest sees %v", names(guestSees))
	}
	if adaSees[1].IsOwnedBy(ada) || !adaSees[1].IsVisibleTo(ada) {
		t.Error("Shared: not Ada's, but visible to her")
	}

	if d, err := sf.DefaultFor(ctx, "posts", "", ada); err != nil || d == nil || d.Name != "Mine" {
		t.Errorf("Ada's default = %+v, %v", d, err)
	}
	if d, err := sf.DefaultFor(ctx, "posts", "", nil); err != nil || d == nil || d.Name != "Preset" {
		t.Errorf("guest default = %+v, %v", d, err)
	}

	// Bob marks another filter: his previous default is unmarked, Ada's stays.
	private, err := model.Query[sf.SavedFilter]().WhereEq("name", "Private").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := private.MakeDefault(ctx); err != nil {
		t.Fatal(err)
	}
	shared, _ = model.Query[sf.SavedFilter]().WhereEq("id", shared.ID).First(ctx)
	if shared.IsDefault {
		t.Error("Bob's previous default still marked")
	}
	if n, _ := model.Query[sf.SavedFilter]().WhereEq("is_default", true).Count(ctx); n != 3 {
		t.Errorf("defaults = %d, want preset, Ada's and Bob's new one", n)
	}

	if n, err := sf.DeleteOwnedBy(ctx, *bob); err != nil || n != 2 {
		t.Errorf("DeleteOwnedBy = %d, %v", n, err)
	}
}

func TestExportAndImportPresets(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	draft := db.NewJSON(map[string]any{"status": map[string]any{"value": "draft"}})
	order := db.NewJSON([]string{"title", "status"})
	create(t, client, sf.SavedFilter{Resource: "posts", Name: "Drafts", Filters: &draft, ColumnOrder: &order, SortColumn: new("created_at")})
	create(t, client, sf.SavedFilter{OwnerID: new("1"), OwnerType: new("users"), Resource: "posts", Name: "Not a preset"})

	payload, err := sf.Export(ctx, "", nil)
	if err != nil || len(payload["saved_filters"]) != 1 || !slices.Equal(payload["saved_filters"][0].ColumnOrder, []string{"title", "status"}) {
		t.Fatalf("Export = %+v, %v", payload, err)
	}
	data, _ := json.Marshal(payload)

	// Into a tenant, locked; a partial row updates only its own keys.
	imported, err := sf.Import(ctx, data, nil, "7", new(true))
	if err != nil || len(imported) != 1 || !imported[0].IsLocked {
		t.Fatalf("Import = %+v, %v", imported, err)
	}
	update := `[
		{"resource": "posts", "name": "Drafts", "search": "go"},
		{"resource": "posts", "name": " "},
		{"name": "no resource"},
		{"resource": "posts", "name": "Bad", "is_public": "yes"}
	]`
	imported, err = sf.Import(ctx, []byte(update), nil, "7", nil)
	if err != nil || len(imported) != 1 {
		t.Fatalf("partial Import = %+v, %v", imported, err)
	}
	drafts := imported[0]
	if drafts.Search == nil || *drafts.Search != "go" {
		t.Errorf("search = %v", drafts.Search)
	}
	if drafts.SortColumn == nil || *drafts.SortColumn != "created_at" || !drafts.IsLocked {
		t.Errorf("kept fields lost: %+v", drafts)
	}
	if n, _ := model.Query[sf.SavedFilter]().Count(ctx); n != 3 {
		t.Errorf("rows = %d", n)
	}
}
