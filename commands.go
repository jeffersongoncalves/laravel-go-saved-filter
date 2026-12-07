package savedfilter

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/model"
)

func repeated(list *[]string) func(string) error {
	*list = nil
	return func(v string) error {
		*list = append(*list, v)
		return nil
	}
}

// ExportCommand is saved-filter:export [--tenant ID] [--resource R ...] [path].
type ExportCommand struct {
	tenant    string
	resources []string
}

func (*ExportCommand) Name() string        { return "saved-filter:export" }
func (*ExportCommand) Description() string { return "Export the preset saved filters as JSON" }
func (c *ExportCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&c.tenant, "tenant", "", "Only this `tenant`'s presets (default: no tenant)")
	flags.Func("resource", "Only this `table` (repeat for more)", repeated(&c.resources))
}
func (*ExportCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "PATH", Description: "Write to this file instead of the console"}}
}
func (c *ExportCommand) Run(ctx context.Context, out *console.Console) error {
	payload, err := Export(ctx, c.tenant, c.resources)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(payload, "", "    ")
	if err != nil {
		return err
	}
	if len(out.Args) == 0 {
		out.Line(string(data))
		return nil
	}
	if err := os.WriteFile(out.Args[0], append(data, '\n'), 0o644); err != nil {
		return err
	}
	out.Infof("Exported to %s.", out.Args[0])
	return nil
}

// ImportCommand is saved-filter:import [--tenant ID] [--locked true|false] <path>.
type ImportCommand struct {
	tenant string
	locked string
}

func (*ImportCommand) Name() string        { return "saved-filter:import" }
func (*ImportCommand) Description() string { return "Import preset saved filters from JSON" }
func (c *ImportCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&c.tenant, "tenant", "", "Import for this `tenant` (default: no tenant)")
	flags.StringVar(&c.locked, "locked", "", "Override is_locked on every imported filter (`true|false`)")
}
func (*ImportCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "PATH", Description: "The JSON file", Required: true}}
}
func (c *ImportCommand) Run(ctx context.Context, out *console.Console) error {
	var locked *bool
	if c.locked != "" {
		v, err := strconv.ParseBool(c.locked)
		if err != nil {
			return fmt.Errorf("--locked must be true or false: %w", err)
		}
		locked = &v
	}
	data, err := os.ReadFile(out.Args[0])
	if err != nil || !json.Valid(data) {
		return fmt.Errorf("%s is not a readable JSON file", out.Args[0])
	}
	imported, err := Import(ctx, data, nil, c.tenant, locked)
	if err != nil {
		return err
	}
	out.Successf("Imported %d preset(s).", len(imported))
	return nil
}

// PruneCommand is saved-filter:prune --resource R ... [--dry-run].
type PruneCommand struct {
	resources []string
	dryRun    bool
}

func (*PruneCommand) Name() string { return "saved-filter:prune" }
func (*PruneCommand) Description() string {
	return "Delete the saved filters of tables that no longer exist"
}
func (c *PruneCommand) Flags(flags *flag.FlagSet) {
	flags.Func("resource", "A removed `table` (repeat for more; required)", repeated(&c.resources))
	flags.BoolVar(&c.dryRun, "dry-run", false, "Count without deleting")
}
func (c *PruneCommand) Run(ctx context.Context, out *console.Console) error {
	if len(c.resources) == 0 {
		return errors.New("pass at least one --resource")
	}
	q := model.Query[SavedFilter]().WhereIn("resource", c.resources)
	if c.dryRun {
		n, err := q.Count(ctx)
		if err != nil {
			return err
		}
		out.Infof("%d saved filter(s) would be deleted.", n)
		return nil
	}
	n, err := q.Delete(ctx)
	if err != nil {
		return err
	}
	out.Successf("%d saved filter(s) deleted.", n)
	return nil
}
