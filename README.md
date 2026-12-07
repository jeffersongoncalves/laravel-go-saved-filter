![Laravel Go Saved Filter](banners/laravel-go-saved-filter.png)

# Laravel Go Saved Filter

[![Release](https://img.shields.io/github/v/release/jeffersongoncalves/laravel-go-saved-filter?style=flat-square)](https://github.com/jeffersongoncalves/laravel-go-saved-filter/releases)
[![Tests](https://img.shields.io/github/actions/workflow/status/jeffersongoncalves/laravel-go-saved-filter/tests.yml?branch=main&label=tests&style=flat-square)](https://github.com/jeffersongoncalves/laravel-go-saved-filter/actions/workflows/tests.yml)
[![License](https://img.shields.io/github/license/jeffersongoncalves/laravel-go-saved-filter?style=flat-square)](LICENSE.md)

Saved table views for [Laravel for Go](https://go.laravel.com). A view stores:

- filters, sort, search and column searches;
- visible columns and column order;
- page size and grouping.

Views are saved per owner, tenant and table. Presets (no owner) are shared with everyone, and each owner has one default view per table.

Go port of [jeffersongoncalves/laravel-saved-filter](https://github.com/jeffersongoncalves/laravel-saved-filter).

> Laravel for Go is in beta (0.x). This module follows it and may break with it until 1.0.

## How it differs from the PHP package

- The PHP package plugs into Filament tables. Laravel for Go has no table UI, so this package is the storage and the rules: your UI (Inertia, HTMX, a JSON API) reads and writes `SavedFilter` rows.
- An owner is an `Owner{Kind, ID}` pair (`savedfilter.NewOwner("users", user.ID)`), not a morph relation. Pruning can't look up foreign models, so call `DeleteOwnedBy(ctx, owner)` when an owner is deleted.
- Scheduled email reports are not ported: they need a report builder and mail from the app.
- Failures come back as `error`; `Import` also errors on a payload that is neither `{"saved_filters": [...]}` nor a list.

## Installation

```bash
go get github.com/jeffersongoncalves/laravel-go-saved-filter
```

```go
import savedfilter "github.com/jeffersongoncalves/laravel-go-saved-filter"

laravel.Options{
	Packages: []laravel.Package{savedfilter.New()},
}
```

Registering adds the `saved_filters` migration and three commands.

## Usage

```go
owner := savedfilter.NewOwner("users", user.ID)

// Presets, public views and the owner's own, in display order ("" = no tenant).
views, err := savedfilter.ForTable("posts", "", owner).Get(ctx)

// The view the table opens with: the owner's default, else a preset default (nil when none).
def, err := savedfilter.DefaultFor(ctx, "posts", "", owner)

filters := db.NewJSON(map[string]any{"status": map[string]any{"value": "draft"}})
view := savedfilter.SavedFilter{
	OwnerType: &owner.Kind, OwnerID: &owner.ID,
	Resource: "posts", Name: "My drafts", Filters: &filters,
}
err = model.Create(ctx, &view)
err = view.MakeDefault(ctx) // unmarks the owner's previous default for "posts"
```

More on `SavedFilter`: `IsPreset()`, `IsOwnedBy(owner)`, `IsVisibleTo(owner)`, `Portable()`, and the package functions `Import(ctx, payload, owner, tenant, locked)` and `Export(ctx, tenant, resources)`.

`ForTable` returns a query builder, so you can add conditions before `Get`. `IsLocked` is stored for your UI to enforce.

## Commands

| Command | What it does |
|---|---|
| `saved-filter:export [--tenant ID] [--resource R ...] [path]` | Writes the presets as `{"saved_filters": [...]}` |
| `saved-filter:import [--tenant ID] [--locked true\|false] <path>` | Creates or updates presets, matched by resource + name |
| `saved-filter:prune --resource R ... [--dry-run]` | Deletes the views of removed tables |

Import skips rows without a resource or a name, and rows with fields of the wrong type. Keys missing from a row keep their current value.

## Testing

```bash
go test ./...
```

## License

The MIT License (MIT). See [LICENSE](LICENSE.md).
