// Package savedfilter stores saved table views for Laravel for Go: filters, sort, search,
// visible columns, column order, page size and grouping, saved per owner, tenant and table.
//
// The PHP package plugs into Filament tables. Laravel for Go has no table UI, so this package
// is the storage and the rules: whatever renders the table (Inertia, HTMX, a JSON API) reads
// and writes SavedFilter rows. An owner is any (kind, id) pair (Owner); a filter without an
// owner is a preset that everyone sees.
package savedfilter

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/schema"
)

// Owner is who a filter belongs to: a kind (users, admins) and an id, stored as strings so
// int, UUID and ULID keys all fit.
type Owner struct {
	Kind string
	ID   string
}

// NewOwner returns the owner kind/id; id is formatted with fmt.Sprint.
func NewOwner(kind string, id any) *Owner { return &Owner{Kind: kind, ID: fmt.Sprint(id)} }

// SavedFilter is a saved table state. OwnerID nil = preset, TenantID nil = no tenant.
type SavedFilter struct {
	ID        int64   `json:"id"`
	OwnerType *string `json:"owner_type"`
	OwnerID   *string `json:"owner_id"`
	TenantID  *string `json:"tenant_id"`
	Resource  string  `json:"resource"` // the table key, such as posts or admin.users
	Name      string  `json:"name"`
	Icon      *string `json:"icon"`
	Color     *string `json:"color"`
	// Filter state, keyed by filter name.
	Filters       *db.JSON[map[string]any] `json:"filters"`
	SortColumn    *string                  `json:"sort_column"`
	SortDirection *string                  `json:"sort_direction"` // asc or desc
	// Column name → visible.
	ToggledColumns *db.JSON[map[string]bool] `json:"toggled_columns"`
	// The columns in display order; nil = the table's own order.
	ColumnOrder *db.JSON[[]string] `json:"column_order"`
	Search      *string            `json:"search"`
	// Column name → search.
	ColumnSearches *db.JSON[map[string]any] `json:"column_searches"`
	// A page size option ("25", "all"); nil = the table's default.
	RecordsPerPage    *string   `json:"records_per_page"`
	Grouping          *string   `json:"grouping"`
	GroupingDirection *string   `json:"grouping_direction"`
	IsDefault         bool      `json:"is_default"`
	IsPublic          bool      `json:"is_public"`
	IsLocked          bool      `json:"is_locked"` // stored for your UI to enforce
	OrderColumn       int64     `json:"order_column"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

func (SavedFilter) TableName() string { return "saved_filters" }

// Portable holds the fields that describe a filter on its own: what Export writes and
// Import reads.
type Portable struct {
	Resource          string          `json:"resource"`
	Name              string          `json:"name"`
	Icon              *string         `json:"icon"`
	Color             *string         `json:"color"`
	Filters           map[string]any  `json:"filters"`
	SortColumn        *string         `json:"sort_column"`
	SortDirection     *string         `json:"sort_direction"`
	ToggledColumns    map[string]bool `json:"toggled_columns"`
	ColumnOrder       []string        `json:"column_order"`
	Search            *string         `json:"search"`
	ColumnSearches    map[string]any  `json:"column_searches"`
	RecordsPerPage    *string         `json:"records_per_page"`
	Grouping          *string         `json:"grouping"`
	GroupingDirection *string         `json:"grouping_direction"`
	IsDefault         bool            `json:"is_default"`
	IsPublic          bool            `json:"is_public"`
	IsLocked          bool            `json:"is_locked"`
	OrderColumn       int64           `json:"order_column"`
}

func whereNullable(q *model.Builder[SavedFilter], column string, value *string) *model.Builder[SavedFilter] {
	if value == nil {
		return q.WhereNull(column)
	}
	return q.WhereEq(column, *value)
}

func ownedBy(q *model.Builder[SavedFilter], owner *Owner) *model.Builder[SavedFilter] {
	if owner == nil {
		return q.WhereNull("owner_id")
	}
	return q.WhereEq("owner_type", owner.Kind).WhereEq("owner_id", owner.ID)
}

func tenantPtr(tenant string) *string {
	if tenant == "" {
		return nil
	}
	return &tenant
}

// unmarkDefaults keeps one default per owner, tenant and table: it unmarks the others.
func (f *SavedFilter) unmarkDefaults(ctx context.Context) error {
	q := model.Query[SavedFilter]().WhereEq("is_default", true).WhereEq("resource", f.Resource)
	q = whereNullable(q, "tenant_id", f.TenantID)
	q = whereNullable(q, "owner_type", f.OwnerType)
	q = whereNullable(q, "owner_id", f.OwnerID)
	if f.ID != 0 {
		q = q.WhereNe("id", f.ID)
	}
	_, err := q.Update(ctx, db.Values{"is_default": false})
	return err
}

// Creating unmarks the owner's other defaults when the new filter is a default.
func (f *SavedFilter) Creating(ctx context.Context) error {
	if f.IsDefault {
		return f.unmarkDefaults(ctx)
	}
	return nil
}

// Updating unmarks the owner's other defaults when the filter becomes a default.
func (f *SavedFilter) Updating(ctx context.Context, values db.Values) error {
	if isDefault, ok := values["is_default"].(bool); ok && isDefault {
		return f.unmarkDefaults(ctx)
	}
	return nil
}

// ForTable returns the filters owner sees on a table, in display order: presets, public
// filters and the owner's own. tenant "" = no tenant; owner nil = presets and public only.
// It's a query: add conditions before Get.
func ForTable(resource, tenant string, owner *Owner) *model.Builder[SavedFilter] {
	q := whereNullable(model.Query[SavedFilter]().WhereEq("resource", resource), "tenant_id", tenantPtr(tenant))
	return q.WhereGroup(func(q *model.Builder[SavedFilter]) *model.Builder[SavedFilter] {
		q = q.WhereNull("owner_id").OrWhereEq("is_public", true)
		if owner != nil {
			q = q.OrWhereGroup(func(q *model.Builder[SavedFilter]) *model.Builder[SavedFilter] { return ownedBy(q, owner) })
		}
		return q
	}).OrderBy("order_column").OrderBy("id")
}

// DefaultFor returns the filter a table opens with for owner: their own default, else a
// preset default. nil when there's none.
func DefaultFor(ctx context.Context, resource, tenant string, owner *Owner) (*SavedFilter, error) {
	defaults, err := ForTable(resource, tenant, owner).WhereEq("is_default", true).Get(ctx)
	if err != nil {
		return nil, err
	}
	for _, own := range []bool{true, false} {
		for i := range defaults {
			if (own && defaults[i].IsOwnedBy(owner)) || (!own && defaults[i].IsPreset()) {
				return &defaults[i], nil
			}
		}
	}
	return nil, nil
}

// IsPreset reports whether the filter has no owner.
func (f *SavedFilter) IsPreset() bool { return f.OwnerID == nil }

// IsOwnedBy reports whether owner owns the filter.
func (f *SavedFilter) IsOwnedBy(owner *Owner) bool {
	return owner != nil && f.OwnerType != nil && f.OwnerID != nil && *f.OwnerType == owner.Kind && *f.OwnerID == owner.ID
}

// IsVisibleTo reports whether owner sees the filter: presets, public filters and their own.
func (f *SavedFilter) IsVisibleTo(owner *Owner) bool {
	return f.IsPreset() || f.IsPublic || f.IsOwnedBy(owner)
}

// MakeDefault marks the filter as the owner's default for its table (unmarks the previous one).
func (f *SavedFilter) MakeDefault(ctx context.Context) error {
	return model.Update(ctx, f, db.Values{"is_default": true})
}

// DeleteOwnedBy deletes every filter of owner: call it when the owner is deleted.
func DeleteOwnedBy(ctx context.Context, owner Owner) (int64, error) {
	return ownedBy(model.Query[SavedFilter](), &owner).Delete(ctx)
}

func jsonValue[T any](v *db.JSON[T]) *T {
	if v == nil {
		return nil
	}
	return &v.V
}

// Portable returns the fields Export writes.
func (f *SavedFilter) Portable() Portable {
	p := Portable{
		Resource: f.Resource, Name: f.Name, Icon: f.Icon, Color: f.Color,
		SortColumn: f.SortColumn, SortDirection: f.SortDirection, Search: f.Search,
		RecordsPerPage: f.RecordsPerPage, Grouping: f.Grouping, GroupingDirection: f.GroupingDirection,
		IsDefault: f.IsDefault, IsPublic: f.IsPublic, IsLocked: f.IsLocked, OrderColumn: f.OrderColumn,
	}
	if v := jsonValue(f.Filters); v != nil {
		p.Filters = *v
	}
	if v := jsonValue(f.ToggledColumns); v != nil {
		p.ToggledColumns = *v
	}
	if v := jsonValue(f.ColumnOrder); v != nil {
		p.ColumnOrder = *v
	}
	if v := jsonValue(f.ColumnSearches); v != nil {
		p.ColumnSearches = *v
	}
	return p
}

// orNull is a JSON column value: NULL for a nil map or slice.
func orNull[T any](v T, isNil bool) any {
	if isNil {
		return nil
	}
	return db.NewJSON(v)
}

func (p Portable) values() db.Values {
	return db.Values{
		"icon": p.Icon, "color": p.Color,
		"filters":            orNull(p.Filters, p.Filters == nil),
		"sort_column":        p.SortColumn,
		"sort_direction":     p.SortDirection,
		"toggled_columns":    orNull(p.ToggledColumns, p.ToggledColumns == nil),
		"column_order":       orNull(p.ColumnOrder, p.ColumnOrder == nil),
		"search":             p.Search,
		"column_searches":    orNull(p.ColumnSearches, p.ColumnSearches == nil),
		"records_per_page":   p.RecordsPerPage,
		"grouping":           p.Grouping,
		"grouping_direction": p.GroupingDirection,
		"is_default":         p.IsDefault, "is_public": p.IsPublic, "is_locked": p.IsLocked,
		"order_column": p.OrderColumn,
	}
}

// Import creates or updates filters from exported rows, matched by resource + name for owner
// and tenant. payload is {"saved_filters": [...]} or a plain list. Rows without a resource or
// a name, or with fields of the wrong type, are skipped. locked, when set, overrides
// is_locked. Keys missing from a row keep their current value.
func Import(ctx context.Context, payload []byte, owner *Owner, tenant string, locked *bool) ([]SavedFilter, error) {
	var wrapped struct {
		Rows []json.RawMessage `json:"saved_filters"`
	}
	rows := wrapped.Rows
	if json.Unmarshal(payload, &wrapped) == nil && wrapped.Rows != nil {
		rows = wrapped.Rows
	} else if err := json.Unmarshal(payload, &rows); err != nil {
		return nil, fmt.Errorf("savedfilter: the payload is neither {\"saved_filters\": [...]} nor a list: %w", err)
	}

	imported := []SavedFilter{}
	for _, raw := range rows {
		var row map[string]any
		if json.Unmarshal(raw, &row) != nil {
			continue
		}
		resource, _ := row["resource"].(string)
		name, _ := row["name"].(string)
		if resource == "" || strings.TrimSpace(name) == "" {
			continue
		}

		q := whereNullable(ownedBy(model.Query[SavedFilter](), owner), "tenant_id", tenantPtr(tenant))
		existing, err := q.WhereEq("resource", resource).WhereEq("name", name).First(ctx)
		found := err == nil
		if err != nil && !db.IsNotFound(err) {
			return imported, err
		}

		// Keys missing from the row keep their current value, like the PHP fill().
		merged := map[string]any{}
		if found {
			current, _ := json.Marshal(existing.Portable())
			_ = json.Unmarshal(current, &merged)
		}
		maps.Copy(merged, row)
		encoded, _ := json.Marshal(merged)
		var p Portable
		if json.Unmarshal(encoded, &p) != nil {
			continue
		}
		if locked != nil {
			p.IsLocked = *locked
		}

		if found {
			if err := model.Update(ctx, &existing, p.values()); err != nil {
				return imported, err
			}
			imported = append(imported, existing)
			continue
		}
		filter := SavedFilter{Resource: p.Resource, Name: p.Name, TenantID: tenantPtr(tenant)}
		if owner != nil {
			filter.OwnerType, filter.OwnerID = &owner.Kind, &owner.ID
		}
		filter.fill(p)
		if err := model.Create(ctx, &filter); err != nil {
			return imported, err
		}
		imported = append(imported, filter)
	}
	return imported, nil
}

func (f *SavedFilter) fill(p Portable) {
	f.Icon, f.Color, f.SortColumn, f.SortDirection, f.Search = p.Icon, p.Color, p.SortColumn, p.SortDirection, p.Search
	f.RecordsPerPage, f.Grouping, f.GroupingDirection = p.RecordsPerPage, p.Grouping, p.GroupingDirection
	f.IsDefault, f.IsPublic, f.IsLocked, f.OrderColumn = p.IsDefault, p.IsPublic, p.IsLocked, p.OrderColumn
	if p.Filters != nil {
		f.Filters = new(db.NewJSON(p.Filters))
	}
	if p.ToggledColumns != nil {
		f.ToggledColumns = new(db.NewJSON(p.ToggledColumns))
	}
	if p.ColumnOrder != nil {
		f.ColumnOrder = new(db.NewJSON(p.ColumnOrder))
	}
	if p.ColumnSearches != nil {
		f.ColumnSearches = new(db.NewJSON(p.ColumnSearches))
	}
}

// Export returns the presets of tenant (only resources, or all when empty) as
// {"saved_filters": [...]}, ordered by resource then display order.
func Export(ctx context.Context, tenant string, resources []string) (map[string][]Portable, error) {
	q := whereNullable(model.Query[SavedFilter]().WhereNull("owner_id"), "tenant_id", tenantPtr(tenant))
	if len(resources) > 0 {
		q = q.WhereIn("resource", resources)
	}
	filters, err := q.OrderBy("resource").OrderBy("order_column").OrderBy("id").Get(ctx)
	if err != nil {
		return nil, err
	}
	rows := make([]Portable, len(filters))
	for i := range filters {
		rows[i] = filters[i].Portable()
	}
	return map[string][]Portable{"saved_filters": rows}, nil
}

// Package registers the saved_filters migration and the export, import and prune commands.
type Package struct{}

// New returns the package.
func New() *Package { return &Package{} }

// Register adds the migration and the commands.
func (*Package) Register(app *laravel.Registrar) error {
	app.Migrations(Migrations...)
	app.Commands(&ExportCommand{}, &ImportCommand{}, &PruneCommand{})
	return nil
}

// Migrations creates saved_filters; Register adds it.
var Migrations = []db.Migration{{Name: "2026_12_06_100000_create_saved_filters_table", Run: createTable}}

func createTable(ctx context.Context) error {
	return schema.Create(ctx, "saved_filters", func(t *schema.Blueprint) {
		t.ID()
		// String keys: owners may use int, UUID or ULID ids. Null owner = preset.
		t.String("owner_type").Nullable()
		t.String("owner_id").Nullable()
		t.String("tenant_id").Nullable()
		t.String("resource")
		t.String("name")
		t.String("icon").Nullable()
		t.String("color").Nullable()
		t.JSON("filters").Nullable()
		t.String("sort_column").Nullable()
		t.String("sort_direction").Length(4).Nullable()
		t.JSON("toggled_columns").Nullable()
		t.JSON("column_order").Nullable()
		t.String("search").Nullable()
		t.JSON("column_searches").Nullable()
		t.String("records_per_page").Length(20).Nullable()
		t.String("grouping").Nullable()
		t.String("grouping_direction").Length(4).Nullable()
		t.Boolean("is_default").Default(false)
		t.Boolean("is_public").Default(false)
		t.Boolean("is_locked").Default(false)
		t.Integer("order_column").Default(0)
		t.Timestamps()
		t.Index("resource", "tenant_id", "owner_id")
		t.Index("owner_type", "owner_id")
	})
}
