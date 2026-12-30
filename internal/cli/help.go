package cli

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/chart"
	"github.com/lealencar/lazydb/internal/clients"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/objectsearch"
	"github.com/lealencar/lazydb/internal/reporttemplate"
	"github.com/lealencar/lazydb/internal/rowdata"
	"github.com/lealencar/lazydb/internal/update"
	"github.com/spf13/pflag"
)

var schemaDiffCommand = command{"diff", "--from NAME --to NAME", "Compare default schema metadata on two saved connections, read-only"}
var errHelpUsage = errors.New("expected lazydb help COMMAND [SUBCOMMAND] --json, see lazydb --help --json for commands")

const queryBudgetHelp = "--budget N implies JSON and excludes --page and --page-token. Fit whole rows within --limit and N estimated tokens, counting one per UTF-8 byte including escaping, metadata and the final newline."
const queryBudgetResult = "With --budget, check estimated_tokens and limited_by (none, rows or budget). Zero rows with truncated=true means the first row did not fit. Select fewer columns or filter the query."

type commandHelp struct {
	Version     string     `json:"version"`
	Path        string     `json:"path"`
	Subcommands []string   `json:"subcommands,omitempty"`
	Forms       []helpForm `json:"forms"`
	ErrorSchema *schema    `json:"error_schema"`
}

type helpForm struct {
	command
	ID          string               `json:"id,omitempty"`
	Flags       map[string]*helpFlag `json:"flags"`
	ExactlyOne  []string             `json:"exactly_one,omitempty"`
	AtMostOne   []string             `json:"at_most_one,omitempty"`
	AtLeastOne  []string             `json:"at_least_one,omitempty"`
	Constraints []string             `json:"constraints,omitempty"`
	Outputs     []string             `json:"outputs"`
	Files       []string             `json:"file_formats,omitempty"`
	Result      *schema              `json:"result_schema,omitempty"`
	Example     string               `json:"example"`
}

type helpFlag struct {
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Shorthand   string   `json:"shorthand,omitempty"`
	Default     string   `json:"default,omitempty"`
	Repeatable  bool     `json:"repeatable,omitempty"`
	Required    bool     `json:"required,omitempty"`
	Requires    []string `json:"requires,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	Minimum     *int     `json:"minimum,omitempty"`
	Maximum     *int     `json:"maximum,omitempty"`
}

// Match exact tokens from the global guide. Never pass the requested operation
// to its parser, resolve a target or inspect user-provided files for help.
func scopedHelp(f *pflag.FlagSet, version, duplicate string, out, stderr io.Writer) int {
	path := f.Args()[1:]
	var invalid bool
	f.Visit(func(flag *pflag.Flag) {
		if flag.Name != "json" && !(flag.Name == "format" && flag.Value.String() == "json") {
			invalid = true
		}
	})
	if len(path) > 2 || duplicate != "" || invalid {
		return report(stderr, true, 2, errHelpUsage)
	}
	doc := commandHelp{Version: version, Forms: []helpForm{}}
	var schemas schemaBuilder
	for _, cmd := range commands {
		name, sub, _ := strings.Cut(cmd.Name, " ")
		if name != path[0] {
			continue
		}
		// "connections" and "connections list" share one command entry.
		if name == "connections" && sub == "" {
			if len(path) == 1 {
				doc.Subcommands = append(doc.Subcommands, "list")
			} else if path[1] == "list" {
				sub, cmd.Name, cmd.Args = "list", "connections list", ""
			}
		}
		if len(path) == 1 && sub != "" {
			doc.Subcommands = append(doc.Subcommands, sub)
			continue
		}
		if len(path) == 2 && (sub == "" || path[1] != sub) {
			continue
		}
		doc.Forms = append(doc.Forms, describeForm(f, cmd, &schemas))
	}
	if len(doc.Forms)+len(doc.Subcommands) == 0 {
		return report(stderr, true, 2, errHelpUsage)
	}
	doc.Path = strings.Join(path, " ")
	doc.ErrorSchema = schemas.errors(doc.Path == "doctor")
	if doc.Path == "report deliver" {
		doc.ErrorSchema.Properties["error"].Properties["quality_rule"] = qualityRuleSchema()
	}
	switch doc.Path {
	case "report", "report run", "report deliver", "render":
		doc.ErrorSchema.Properties["error"].Properties["contract"] = schemas.contractViolation()
	}
	if schemas.err != nil {
		return report(stderr, true, 1, errors.New("cannot build command schema"))
	}
	return output(out, stderr, doc)
}

func (cmd command) formID() string {
	if cmd == schemaDiffCommand {
		return "schema"
	}
	if cmd.Name == "diff" {
		return "rows"
	}
	return ""
}

// Keep the flag selection, effective defaults, output alternatives and schema
// for each operation together. Only read registered metadata, never flag values.
func describeForm(f *pflag.FlagSet, cmd command, schemas *schemaBuilder) helpForm {
	form := helpForm{command: cmd, ID: cmd.formID(), Flags: map[string]*helpFlag{}}
	flags := form.Flags
	add := func(names ...string) {
		for _, name := range names {
			flag := f.Lookup(name)
			_, repeatable := flag.Value.(pflag.SliceValue)
			flags[name] = &helpFlag{Type: flag.Value.Type(), Description: flag.Usage,
				Shorthand: flag.Shorthand, Default: flag.DefValue, Repeatable: repeatable}
		}
	}
	rule := func(text string) { form.Constraints = append(form.Constraints, text) }
	targets := []string{"conn", "dsn", "sqlite", "demo"}
	target := func(explicit bool) {
		add(targets...)
		add("timeout")
		if explicit {
			form.ExactlyOne = targets
		} else {
			form.AtMostOne = targets
			rule("Supply one target or set LAZYDB_DSN.")
		}
	}
	limit := func(normal, maximum int) {
		add("limit")
		l := flags["limit"]
		l.Description = "Maximum rows or catalog results"
		l.Minimum = new(1)
		if maximum > 0 {
			l.Maximum = &maximum
		}
		l.Default = ""
		if normal > 0 {
			l.Default = strconv.Itoa(normal)
		}
	}
	sql := func() {
		add("file")
		rule("Supply SQL as one argument, --file or stdin.")
	}
	offline := func() {
		add("input")
		flags["input"].Enum = []string{"json", "jsonl", "csv"}
		if cmd.Name == "render" {
			flags["input"].Enum = append(flags["input"].Enum, "parquet")
			rule("Parquet and --column require --paged. Use --paged with --interactive and a local regular file. Records are validated on demand, up to 1 MiB each.")
		}
		rule(fmt.Sprintf("In-memory inputs allow %d bytes, %d rows, %d columns and %d cells.", rowdata.MaxBytes, rowdata.MaxRows, rowdata.MaxColumns, rowdata.MaxCells))
	}
	switch cmd.Name {
	case "watch", "draft", "mcp", "completion", "approvals", "activity":
		// These commands have no CLI JSON success mode.
	default:
		add("format", "json")
		form.Outputs = []string{"json", "table"}
		flags["format"].Enum = form.Outputs
		flags["format"].Description = "Output format. --json requires JSON output."
	}

	switch cmd.Name {
	case "diff":
		if form.ID == "schema" {
			add("from", "to", "timeout")
			flags["from"].Required, flags["to"].Required = true, true
			form.Result = schemas.schemaDiff()
			rule("Check partial, issues on both sides and different_dialects. SQL expressions are withheld.")
			form.Example = "lazydb diff --from staging --to production --json"
			break
		}
		offline()
		add("key", "interactive")
		flags["key"].Required = true
		limit(0, 0)
		rule("Use - for at most one input. Match unique column labels and unique keys on both sides.")
		rule(fmt.Sprintf("Limit differences after comparison. Table output defaults to %d, JSON and interactive output to all differences.", defaultLimit))
		form.Outputs = append(form.Outputs, "interactive")
		form.Result = schemas.of(rowdata.Diff{})
		form.Example = "lazydb diff before.json after.json --key id --json"
	case "diff query":
		add("from", "to", "file", "key", "mask", "timeout")
		flags["from"].Required, flags["to"].Required, flags["key"].Required = true, true, true
		limit(defaultLimit, export.DisplayMaxRows)
		flags["limit"].Description = "Maximum rows read per connection"
		rule("Use two distinct, exact saved names and one reviewed read-only query from --file or stdin. Repeat --key for a unique composite key.")
		rule(queryDiffTiming + " Both reads share the timeout. Check before_truncated and after_truncated before interpreting absences.")
		rule("Match keys and changes before applying --mask to both sides. masked_columns gives zero-based indexes in from order.")
		form.Result = schemas.of(queryDiffResult{})
		form.Example = "lazydb diff query --from staging --to production --key id -f items.sql --json"
	case "drivers":
		form.Result = object(properties{"drivers": schemas.of(driverInfo())})
	case "capabilities":
		form.AtMostOne = []string{"conn", "demo", "policy", "discovery", "grant"}
		add(form.AtMostOne...)
		add("require-approval", "timeout")
		form.Outputs = []string{"json"}
		flags["format"].Enum = form.Outputs
		flags["format"].Default = "json"
		flags["timeout"].Description = "MCP connection and per-call timeout before policy limits and expiry"
		rule("Offline only. No target by default. --conn accepts a saved name or client alias. A URL stored outside the profile leaves the driver unknown.")
		rule("Match the MCP launch flags. --require-approval needs an explicit selection and a private inbox directory. It is mandatory for propose_export grants.")
		rule("Only MCP is subject to these grants. For discovery use each public connection's own tools and limits. Database privileges remain unknown.")
		form.Example = "lazydb capabilities --json"
		form.Result = schemas.of(capabilityInfo{})
		if schemas.err == nil {
			form.Result.Properties["schema_version"] = constant(1)
			form.Result.Properties["offline"] = constant(true)
			form.Result.Properties["database_privileges"] = constant("unknown")
		}
	case "setup":
		rule("Only bare setup with terminal input and output starts the wizard. A save requires explicit confirmation.")
		rule("Use --json or --format for offline discovery. A pipe on either stream defaults to JSON. Executable presence does not imply sign-in.")
		form.Outputs = append(form.Outputs, "interactive")
		form.Result = schemas.of(setupStatus{})
	case "update":
		add("apply")
		flags["apply"].Description = "Install the latest verified stable release on supported standalone installations."
		rule("Omit --apply to check GitHub without installing. Replacement requires a user-owned standalone release in ~/bin or ~/.local/bin on Linux or macOS. Windows supports checks only.")
		form.Result = schemas.of(update.Result{})
		form.Result.Properties["status"].Enum = []any{"current", "available", "updated"}
	case "clients":
		rule("List client references offline. Check each status and choose --conn NAME or a listed --conn CLIENT/ALIAS such as acme/prod.")
		rule("Names are exact. Use clients add to look up a client named add.")
		form.Result = object(properties{"clients": schemas.of([]clients.Workspace{})})
	case "clients add":
		add("profile")
		rule("Choose a new, case-sensitive client name. Omit --profile for an empty workspace or repeat it once per ungrouped saved profile.")
		form.Result = object(properties{"action": constant("add"), "name": {Type: "string"}, "profiles": schemas.of([]string{})})
		form.Example = "lazydb clients add acme --json"
	case "config path":
		form.Result = object(properties{"path": {Type: "string"}})
	case "config check":
		form.Result = object(properties{"valid": constant(true)})
	case "doctor":
		add(targets...)
		add("ping", "timeout")
		form.AtMostOne = targets
		rule("Offline by default. --ping requires one explicit target. Targets and --timeout require --ping.")
		rule("Failed checks produce a diagnostic report on stderr. Usage errors use the standard envelope.")
		form.Result = schemas.doctor(true)
	case "connections", "connections list", "report list", "report presets":
		key := "connections"
		if cmd.Name == "report list" {
			key = "reports"
		} else if cmd.Name == "report presets" {
			key = "presets"
		}
		form.Result = object(properties{key: schemas.of([]string{})})
	case "connections op-list":
		rule(fmt.Sprintf("Supply one vault ID and either databases for the Database category or fields with 1–%d distinct item IDs. Only this discovery step calls op.", maxOPItems))
		rule("At most 4096 choices in total. Labels can repeat. Use the exact IDs to select items and override field names.")
		form.Result = schemas.of(opListResult{})
		form.Example = "lazydb connections op-list v2 databases --json"
	case "connections import-op":
		add("file", "dry-run", "apply", "review-id")
		flags["file"].Required = true
		form.ExactlyOne = []string{"dry-run", "apply"}
		flags["apply"].Requires = []string{"review-id"}
		flags["review-id"].Requires = []string{"apply"}
		rule(fmt.Sprintf("Use version 1 or 2 JSON with vault (one ID) and profiles (1–%d entries, %d bytes maximum). Use --file - for stdin.", config.MaxImportProfiles, config.MaxImportBytes))
		rule("Each profile needs name, item ID and either url_field or fields. Production is optional. In version 1, client optionally names an existing client. Use fields.driver with optional field overrides as for connections add, without a nested item.")
		rule("Version 2 requires a top-level client with name and create (true for new, false to extend). Give each profile an alias instead of client and optional required_report_masks mapping report names to nonempty arrays of output labels. Review mask_counts against the private file.")
		rule("Review conflicts, names, clients, production and drivers offline. from_url means the driver is unknown until connection. Apply the unchanged selection with the review_id from a conflict-free --dry-run.")
		form.Result = schemas.of(opImportResult{})
		form.Example = "lazydb connections import-op --file selection.json --dry-run --json"
	case "connections import":
		add("file", "dry-run", "apply")
		flags["file"].Required = true
		form.ExactlyOne = []string{"dry-run", "apply"}
		rule(fmt.Sprintf("Use a version 1 JSON object with a profiles array (1–%d entries, %d bytes maximum). Use --file - for stdin.", config.MaxImportProfiles, config.MaxImportBytes))
		rule("Each new name needs one of env, sqlite, secret_ref (see connections add --secret-ref) or op_fields. Optional fields are production (boolean) and client (existing name).")
		rule("For op_fields supply an object with driver, item (op://vault/item), host_field, username_field, password_field and database_field (service_field for Oracle). Omit port_field to use the default port.")
		rule("Review --dry-run first. --apply validates again and saves the entire batch without resolving secrets or opening databases.")
		form.Result = schemas.of(importResult{})
		form.Example = "lazydb connections import --file profiles.json --dry-run --json"
	case "connections add", "connections migrate", "connections remove":
		rule("Use an exact saved connection name. Client aliases are only for --conn.")
		_, action, _ := strings.Cut(cmd.Name, " ")
		form.Result = object(properties{"action": constant(action), "name": {Type: "string"}})
		if action == "add" {
			form.ExactlyOne = []string{"env", "keyring", "op-item", "secret-ref", "sqlite"}
			add(form.ExactlyOne...)
			add(opFieldFlags...)
			flags["op-item"].Requires = []string{"op-driver"}
			flags["op-driver"].Enum = opDrivers
			for _, name := range opFieldFlags {
				flags[name].Requires = []string{"op-item"}
			}
			rule("Use --op-item op://vault/item and --op-driver with field names or section/field selectors only. Oracle uses --op-service-field in place of --op-database-field. Only map --op-port-field for an explicit port.")
			add("client", "production", "ssh", "ssh-known-hosts")
			flags["ssh-known-hosts"].Requires = []string{"ssh"}
			rule("--keyring reads a URL privately from stdin. --secret-ref stores a public reference, resolved only on connection. --ssh requires --env, --secret-ref, --op-item or --keyring.")
			rule("--client requires an exact existing client name. A profile can belong to only one client.")
			form.Result.Properties["client"] = &schema{Type: "string"}
			form.Example = "lazydb connections add acme-prod --client acme --env ACME_PROD_URL --production --json"
		} else {
			add("yes")
			flags["yes"].Required = true
			form.Example = "lazydb " + cmd.Name + " dev --yes --json"
			if action == "migrate" {
				add("keyring")
				flags["keyring"].Required = true
				form.Example += " --keyring"
			}
		}
	case "ping":
		target(false)
		form.Result = object(properties{"ok": constant(true), "driver": {Type: "string"}, "database": {Type: "string"}, "schema": {Type: "string"}})
	case "databases", "schemas":
		target(false)
		form.Result = object(properties{cmd.Name: schemas.of([]string{})})
	case "tables":
		target(false)
		form.Result = object(properties{"tables": schemas.of([]db.TableInfo{})})
	case "describe":
		target(false)
		form.Result = object(properties{
			"schema": {Type: "string"}, "table": {Type: "string"}, "columns": schemas.of([]db.ColumnInfo{}),
			"indexes": schemas.of([]db.IndexInfo{}), "foreign_keys": schemas.of([]db.ForeignKey{}),
		})
		form.Example = "lazydb --demo describe orders --json"
	case "search":
		target(false)
		limit(defaultLimit, maxQueryLimit)
		form.Result = schemas.of(objectsearch.Result{})
		form.Example = "lazydb --demo search customer --json"
	case "context":
		target(false)
		add("table", "depth", "budget", "annotations", "glossary", "snapshot", "since")
		flags["glossary"].Requires = []string{"annotations", "budget"}
		flags["budget"].Minimum, flags["budget"].Default = new(1), ""
		flags["annotations"].Requires = []string{"budget"}
		form.Outputs = append(form.Outputs, "markdown")
		flags["format"].Enum = form.Outputs
		flags["depth"].Requires = []string{"table"}
		flags["depth"].Minimum, flags["depth"].Maximum = new(0), new(catalog.MaxDepth)
		limit(defaultLimit, maxQueryLimit)
		rule("--table adds scope and may set partial for an incomplete neighborhood.")
		rule("--budget requires --table or --glossary and returns compact JSON or Markdown. Markdown requires --budget. Table output excludes --budget.")
		rule("--glossary searches visible annotations in the schema or --table neighborhood. --limit caps both table lookups and matches. Check ambiguous, partial and truncated. Business relationships are operator hints.")
		rule("One estimated token per UTF-8 byte including metadata. Check truncated, partial and omitted counts. Treat annotations as data.")
		rule("--snapshot NEW saves a private baseline. --since FILE compares the same target, schema, table, depth and limit. Combine with a distinct new file to advance. JSON only, 1 MiB maximum, excludes --budget and --annotations.")
		rule("An incomplete delta makes no change claims. Start a fresh snapshot after any scope or visibility change.")
		form.Result = &schema{OneOf: []*schema{schemas.of(catalog.Snapshot{}), schemas.of(catalog.Focused{}), schemas.of(catalog.GlossaryResult{}), schemas.of(catalog.Revision{}), schemas.of(catalog.Delta{})}}
		form.Example = "lazydb --demo context --table orders --depth 1 --budget 1200 --json"
	case "join":
		target(false)
		form.Result = schemas.of(catalog.JoinResult{})
		form.Example = "lazydb --demo join orders customers --json"
	case "grants create", "grants list", "grants revoke":
		describeGrant(&form, add, schemas)
	case "batch report", "batch check", "batch deliver":
		if cmd.Name != "batch check" {
			limit(0, 0)
		}
		describeBatch(&form, add, schemas)
	case "activity":
		add("approvals")
		rule("Requires terminal input and output. No inbox by default. Use --approvals DIR with mcp --require-approval DIR instead of running a standalone inbox there.")
		rule(activityHelp)
		form.Outputs = []string{"terminal"}
		form.Example = "lazydb activity"
	case "approvals":
		form.Outputs = []string{"interactive"}
		form.Example = "lazydb approvals /private/reviews"
		rule("Operator terminal only. Use an existing private absolute directory owned by your user on Linux or macOS.")
	case "receipts list", "receipts trend", "receipts paths", "receipts clear":
		describeReceipts(&form, add, schemas)
	case "mcp restrict":
		describeMCPRestrict(&form, add, schemas)
	case "analysis save", "analysis inspect", "analysis read", "analysis delete", "analysis prune", "open":
		describeAnalysis(&form, add, schemas)
	case "mcp receipt":
		describeMCPReceipt(&form, schemas)
	case "schedule plan", "schedule enable", "schedule list", "schedule pause", "schedule resume", "schedule remove", "schedule run", "schedule receipts":
		describeSchedule(&form, add, schemas)
	case "agent init":
		describeAgentInit(&form, add, schemas)
	case "agent session":
		describeAgentSession(&form, add, schemas)
	case "mcp":
		rule(activityHelp)
		add(targets...)
		add("timeout", "policy", "discovery", "grant", "require-approval", "keep-receipts")
		describeRetention(&form)
		rule(deliveryHistoryGuide)
		form.AtMostOne = append(targets, "policy", "discovery", "grant")
		rule("Use a single target, LAZYDB_DSN, one policy file or --grant ID. --policy requires an exact saved profile name and never expands aliases.")
		rule("--grant requires an active local task grant. Only --timeout, --require-approval and --keep-receipts may accompany it. No fallback to LAZYDB_DSN.")
		rule("A propose_export grant requires --require-approval DIR. The caller supplies sql and receives only a receipt.")
		rule(mcpRecoveryHelp)
		rule("--discovery enables offline list_connections. Pass an exact public name as connection on every other call. Neither policy falls back to LAZYDB_DSN.")
		rule("Context snapshots are session-only by default. In a --policy or --discovery grant with context, set context_ttl_seconds from 1 to 86400 to reuse one baseline across sessions.")
		rule("--require-approval DIR works with --demo, --conn, --grant, --policy or --discovery. Run lazydb approvals DIR or lazydb activity --approvals DIR in a separate operator terminal on Linux or macOS.")
		form.Outputs = []string{"mcp_stdio"}
		form.Example = "lazydb --demo mcp"
	case "completion":
		form.Outputs = []string{"shell_script"}
		form.Example = "lazydb completion bash"
	case "dashboard":
		target(true)
		add("file", "html", "param")
		flags["file"].Required, flags["html"].Required = true, true
		rule("Use a local layout file and a new HTML path. Supply each shared parameter once.")
		form.Files = []string{"html"}
		form.Result = schemas.of(export.DashboardSummary{})
		form.Example = "lazydb --demo dashboard -f layout.json --html overview.html --json"
	case "report describe":
		add("preset")
		rule("Pass either a template name or --preset NAME. Preset defaults and mask labels are private.")
		form.Result = &schema{OneOf: []*schema{schemas.of(reporttemplate.Template{}), object(properties{
			"name": {Type: "string"}, "report": {Type: "string"}, "parameters": schemas.of([]reporttemplate.Parameter{}),
			"mask_count": {Type: "integer", Minimum: new(1.0)}, "formats": schemas.of([]string{}), "has_theme": {Type: "boolean"},
		})}}
		form.Example = "lazydb report describe sales --json"
	case "report incremental":
		limit(0, 0)
		describeIncremental(&form, add, schemas)
	case "report deliver":
		target(true)
		limit(0, 0)
		describeDelivery(&form, add, schemas)
	case "report package":
		target(true)
		describePackage(&form, add, schemas)
	case "report bundle":
		describeBundle(&form, add, schemas)
	case "report preview":
		target(true)
		add("param", "mask", "preset")
		limit(defaultPreviewLimit, maxPreviewLimit)
		rule("Use a template name or --preset NAME. Supply each required parameter once. Profile and preset masks always apply. A preview never writes files.")
		form.Result = rowsSchema(false)
		form.Example = "lazydb --demo report preview sales --param month=2026-01 --json"
	case "report verify":
		add("require-mask")
		rule("Pass a trusted local manifest. Use a dedicated directory or list the exact sibling filenames to check. No database target.")
		rule(verifyRule)
		form.Result = schemas.of(export.Verification{})
		if schemas.err == nil {
			declared := form.Result.Properties["declared"].Properties
			declared["version"] = constant(1)
			declared["completeness"].Enum = []any{"complete", "incomplete", "unknown"}
			file := form.Result.Properties["observed"].Properties["files"].Items
			file.Properties["status"].Enum = []any{"match", "changed", "missing", "not_selected", "unsafe", "unreadable"}
		}
		form.Example = "lazydb report verify delivery.json --require-mask 1 --json"
	case "report compare":
		add("conn", "period", "before", "after", "param", "key", "value", "mask", "timeout")
		for _, name := range []string{"conn", "period", "before", "after", "key", "value"} {
			flags[name].Required = true
		}
		limit(defaultLimit, export.DisplayMaxRows)
		flags["limit"].Description = "Maximum rows read per period"
		rule("Choose one saved report and one month or date parameter with distinct --before and --after values. Supply each remaining --param once.")
		rule("Repeat --key for a unique composite key and --value for numeric columns. Use distinct exact labels. Profile masks and --mask exclude columns from both selections.")
		rule(reportCompareTiming + " Both reads share the timeout. Truncated, empty or NULL-containing inputs have no total for the affected field. Zero baselines have no percentage change.")
		form.Result = schemas.of(reportCompareResult{})
		form.Example = "lazydb --conn shop report compare sales --period month --before 2026-01 --after 2026-02 --param customer=7 --key sku --value amount --json"
	case "report", "report run", "render":
		add(reportFormats...)
		add("contract")
		rule(contractRule)
		add("mask", "chart", "x", "y", "unit", "title", "report-theme", "require-complete")
		flags["chart"].Enum = []string{"line", "bar", "auto"}
		for _, name := range []string{"x", "y", "unit"} {
			flags[name].Requires = []string{"chart"}
		}
		limit(0, 0)
		form.Files = reportFormats
		form.Outputs = append(form.Outputs, "terminal_chart")
		rule("Use distinct new paths. --title requires PDF or HTML. For HTML, --report-theme FILE overrides the preset theme, then the client's report_theme. A nonempty --title overrides the theme title.")
		rule("Use --require-complete with file destinations to reject exports unless metadata.completeness is complete.")
		rule(fmt.Sprintf("Charts default to %d rows, maximum %d. Line and bar require distinct --x and --y. Auto excludes both. Charts with files or JSON require HTML.", defaultLimit, chart.MaxRows))
		form.Result = schemas.of(export.Summary{})
		if cmd.Name == "render" {
			offline()
			rule("--require-complete needs positional JSON with truncated=false. Truncation fails with export_incomplete and unknown completeness with export_unverified.")
			add("file", "interactive", "paged", "column", "client")
			flags["client"].Requires = []string{"html"}
			rule("Preview a client theme offline with --client NAME --html FILE and supplied rows. No profile or profile masks are selected.")
			flags["paged"].Requires = []string{"file", "interactive"}
			flags["column"].Requires = []string{"paged"}
			form.Outputs = append(form.Outputs, "interactive")
			rule(fmt.Sprintf("Read stdin or --file. Table output defaults to %d rows. JSON, files and interactive output default to all rows. Interactive mode excludes charts and files.", defaultLimit))
			rows := rowsSchema(false)
			rows.Description = "Without file destinations"
			form.Result.Description = "With file destinations"
			form.Result = &schema{OneOf: []*schema{rows, form.Result}}
			form.Example = "lazydb render --input csv -f sales.csv --json"
			break
		}
		target(false)
		add("dry-run", "keep-receipts", "manifest")
		rule("Use --manifest NEW.json beside every output file for report verify. The receipt lists it separately as manifest.")
		describeRetention(&form)
		rule("SQL limits define the result. If --limit or the chart cap omits a row, --require-complete fails with export_incomplete.")
		rule("--dry-run validates report inputs offline and returns a plan. A live export requires a target and JSON export receipts require a file destination. Without a chart or --limit, export all rows.")
		form.Result = &schema{OneOf: []*schema{form.Result, schemas.of(reportPlan{})}}
		form.AtLeastOne = append([]string{"chart", "suggest-masks"}, reportFormats...)
		if cmd.Name == "report" {
			sql()
			form.Example = "lazydb --demo report 'SELECT id FROM orders' --csv orders.csv --json"
		} else {
			add("param", "output-dir", "output-format", "preset", "delivery-id")
			flags["delivery-id"].Requires = []string{"conn", "keep-receipts"}
			rule("For receipts trend, supply a new --delivery-id per logical delivery and reuse it on retries. Use the same naming rules as report names.")
			flags["output-format"].Enum = reportFormats
			flags["output-format"].Requires = []string{"output-dir"}
			rule("--output-dir requires --output-format or --preset. Live presets require an explicit target and fix the formats and masks. Omit --output-format and --chart with --preset. Theme and title overrides require HTML for presets.")
			form.AtLeastOne = append(form.AtLeastOne, "output-dir")
			rule("Supply each required parameter once. Directory output excludes explicit paths and requires distinct formats. --mask adds to required profile and preset masks.")
			form.Example = "lazydb --demo report run sales --param month=2026-01 --csv sales.csv --json"
		}
	case "watch":
		target(false)
		add("key", "interval", "file")
		flags["key"].Required, flags["interval"].Required = true, true
		limit(defaultLimit, watchMaxRows)
		rule("Read SQL from --file or stdin. Requires terminal output, unique keys, --interval 1s to 1h and --timeout up to 5m.")
		form.Outputs = []string{"terminal"}
		form.Example = "lazydb --demo watch --interval 5s --key id -f orders.sql"
	case "draft":
		add("demo", "conn", "file")
		form.ExactlyOne = []string{"demo", "conn"}
		flags["file"].Description = "Local SQL file. Omit or use - for piped stdin."
		rule("Requires terminal output and a keyboard terminal. No implicit target. Opens an unsaved copy and loads the catalog without executing the draft.")
		rule("Use nonempty UTF-8 SQL with spaces for indentation, up to 1 MiB and 10,000 lines.")
		form.Outputs = []string{"terminal"}
		form.Example = "lazydb --demo draft -f orders.sql"
	case "query":
		target(false)
		sql()
		add("page", "page-token", "budget")
		flags["budget"].Minimum, flags["budget"].Default = new(1), ""
		limit(defaultLimit, maxQueryLimit)
		form.Outputs = append(form.Outputs, "csv")
		flags["format"].Enum = form.Outputs
		rule(fmt.Sprintf("Paging requires JSON, --limit up to %d and a single-table SELECT ordered by columns ending with the full non-null primary key. Only truncated pages include next_page_token.", db.MaxPageSize))
		rule(queryBudgetHelp)
		rule(queryBudgetResult)
		rule("ClickHouse accepts SELECT only, without INTO, FORMAT, TOTALS, SETTINGS or token paging.")
		form.Result = rowsSchema(true)
		form.Example = "lazydb --demo query 'SELECT id FROM orders ORDER BY id' --limit 2 --json"
	case "explain":
		target(false)
		sql()
		rule("Use one SELECT or VALUES, optionally with read-only WITH. The plan depends on the database driver.")
		form.Result = planSchema()
		form.Example = "lazydb --demo explain 'SELECT id FROM orders' --json"
	case "workbook":
		add("file", "xlsx", "mask")
		flags["file"].Required, flags["xlsx"].Required = true, true
		rule("Use a local TOML plan and a new XLSX path. Each mask must match every sheet.")
		form.Files = []string{"xlsx"}
		form.Result = schemas.of(export.WorkbookSummary{})
		form.Example = "lazydb workbook -f plan.toml --xlsx summary.xlsx --json"
	case "stats", "stats query":
		add("column", "metrics", "mask")
		flags["metrics"].Enum = statsMetrics
		flags["metrics"].Default = strings.Join(defaultStatsMetrics, ",")
		limit(0, 0)
		rule("Summarize all rows unless limited. Use distinct columns and metrics. Masked columns are omitted.")
		if cmd.Name == "stats query" {
			target(false)
			sql()
			form.Example = "lazydb --demo stats query 'SELECT total FROM orders' --json"
		} else {
			offline()
			add("file")
			form.Example = "lazydb stats -f sales.json --json"
		}
		form.Result = schemas.stats()
	case "sql":
		sql()
		form.Example = "lazydb sql -f orders.sql --json"
		form.Result = object(properties{"sql": {Type: "string"}})
	}
	switch cmd.Name {
	case "report", "report run", "report preview", "render":
		add("suggest-masks", "mask-suggested")
		rule(maskSuggestionRule)
		review := schemas.of(export.MaskReview{})
		review.Description = "With --suggest-masks"
		if len(form.Result.OneOf) == 0 {
			form.Result = &schema{OneOf: []*schema{form.Result}}
		}
		form.Result.OneOf = append(form.Result.OneOf, review)
	}
	if form.Example == "" {
		prefix := "lazydb "
		if flags["demo"] != nil && cmd.Name != "doctor" {
			prefix += "--demo "
		}
		form.Example = prefix + cmd.Name + " --json"
	}
	if flags["interactive"] != nil {
		rule("--interactive requires a terminal and excludes JSON.")
	}
	if flags["timeout"] != nil {
		rule("--timeout must be positive.")
	}
	for _, flag := range flags {
		if flag.Required {
			flag.Default = ""
		}
	}
	if form.Result != nil {
		form.Result.Schema = schemaDraft
	}
	return form
}
