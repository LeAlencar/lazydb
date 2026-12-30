// Package cli provides the non-interactive entry point for people and agents.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/chart"
	"github.com/lealencar/lazydb/internal/clients"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/contract"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/mcpserver"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/secretref"
	"github.com/lealencar/lazydb/internal/sshtunnel"
	"github.com/lealencar/lazydb/internal/tui"
	"github.com/spf13/pflag"
)

type command struct {
	Name        string `json:"name"`
	Args        string `json:"arguments"`
	Description string `json:"description"`
}

var commands = []command{
	{"diff", "BEFORE AFTER --key COLUMN", "Compare local rows by key"},
	schemaDiffCommand,
	{"diff query", "--from NAME --to NAME --key COLUMN [-f PATH]", "Compare a read-only query on two profiles"},
	{"drivers", "", "List engines and URL examples"},
	{"capabilities", "[--conn NAME | --demo | --policy FILE | --discovery FILE | --grant ID] [--require-approval DIR] [--timeout DURATION] [--json]", "Inspect CLI and MCP support and limits offline"},
	{"setup", "[--json]", "Guide setup or list local providers with --json"},
	{"update", "[--apply]", "Check for updates. Install only with --apply"},
	{"config path", "", "Locate config.json"},
	{"config check", "", "Validate settings, masks and references offline"},
	{"clients", "[NAME]", "List client profiles and resources offline"},
	{"clients add", "NAME [--profile NAME]...", "Group saved profiles in a new workspace"},
	{"doctor", "[--ping TARGET]", "Check config offline or ping an explicit target"},
	{"connections", "[list]", "List names without credentials"},
	{"connections add", "NAME [--client NAME]", "Save a connection with optional SSH"},
	{"connections migrate", "NAME --keyring --yes", "Move a profile to the OS keyring"},
	{"connections remove", "NAME --yes", "Remove a profile and its keyring entry"},
	{"connections import", "--file FILE (--dry-run | --apply)", "Review or save profiles from JSON offline"},
	{"connections op-list", "VAULT_ID (databases | fields ITEM_ID...)", "List 1Password items or fields"},
	{"connections import-op", "--file FILE (--dry-run | --apply --review-id ID)", "Review or save 1Password profiles offline"},
	{"ping", "", "Verify target and default schema"},
	{"databases", "", "List accessible databases"},
	{"schemas", "", "List user schemas"},
	{"tables", "[schema]", "List tables and views"},
	{"describe", "[schema] table", "Inspect columns, indexes and foreign keys"},
	{"search", "[schema] TERM", "Find tables, views, columns and indexes"},
	{"context", "[schema]", "Explore schema keys, glossary or snapshot changes"},
	{"join", "[schema] FROM TO", "Find shortest foreign key paths"},
	{"grants create", "--conn NAME --task ID --ttl DURATION (--tool NAME ... | (--report NAME | --tool propose_export --allow-sql) --output-dir DIR --output-format FORMAT --mask LABEL)", "Grant limited MCP access on a non-production profile"},
	{"grants list", "", "List MCP task grants and status"},
	{"grants revoke", "ID", "Revoke a grant and stop live calls"},
	{"activity", "[--approvals DIR]", "Monitor local MCP tasks and review requests"},
	{"approvals", "DIR", "Review MCP queries and exports privately"},
	{"agent init", agentInitArgs, "Preview skill and MCP setup. Write with --apply"},
	{"agent session", agentSessionArgs, "Preview a limited non-production MCP grant. Create with --apply"},
	{"mcp", "[--policy FILE | --discovery FILE | --grant ID] [--require-approval DIR]", "Serve read-only MCP tools and optionally export approved reports"},
	mcpRestrictCommand,
	{"mcp receipt", "REQUEST_ID", "Check an MCP export outcome offline"},
	{"completion", "bash|zsh|fish", "Print a shell completion script offline"},
	{"receipts list", "[TERM]", "Search private history by profile, source, verification or format"},
	{"receipts trend", "NAME --conn PROFILE", "Compare past row counts with a rolling median"},
	{"receipts paths", "ID", "Show recorded report paths offline"},
	{"receipts clear", "--yes", "Clear receipts, keeping report files"},
	{"schedule plan", "NAME [-f JOB.toml]", "Preview future report runs offline"},
	{"schedule enable", "NAME -f JOB.toml", "Save a schedule without installing a timer"},
	{"schedule list", "", "List schedules and outcomes"},
	{"schedule pause", "NAME", "Pause scheduled runs"},
	{"schedule resume", "NAME", "Resume scheduled runs"},
	{"schedule remove", "NAME", "Delete schedule and receipts, keeping exports"},
	{"schedule run", "NAME", "Check the latest run due today"},
	{"schedule receipts", "NAME", "Show recent attempts and missed runs"},
	{"dashboard", "-f LAYOUT.json --html NEW.html", "Combine saved reports on one target"},
	batchReportCommand,
	batchCheckCommand,
	batchDeliverCommand,
	{"report list", "", "List saved report names offline"},
	{"report presets", "", "List saved report preset names offline"},
	{"report describe", "NAME | --preset NAME", "Show parameter types and requirements offline"},
	{"report preview", "NAME | --preset NAME", fmt.Sprintf("Show a read-only sample on an explicit target, no files (--limit 1–%d, default %d)", maxPreviewLimit, defaultPreviewLimit)},
	{"report compare", reportCompareArgs, "Compare two periods by key without returning rows"},
	{"report run", "NAME | --preset NAME", "Run a saved report with parameters and optional exports"},
	incrementalCommand,
	deliverCommand,
	packageCommand,
	bundleCommand,
	{"report verify", "MANIFEST [NAME ...]", "Verify files against a trusted manifest offline"},
	{"watch", "--interval DURATION --key COLUMN [-f PATH]", "Watch a read-only query in the terminal"},
	{"draft", "(--demo | --conn NAME) [-f PATH]", "Open SQL from a local file or stdin in a fresh terminal editor without running it"},
	{"query", "[SQL]", "Run one read-only statement from an argument, --file or stdin. Use --budget N for a bounded JSON preview"},
	{"explain", "[SQL]", "Estimate a read-only query plan from an argument, --file or stdin (SQLite and PostgreSQL)"},
	{"report", "[SQL]", "Stream query results to CSV, PDF, HTML, XLSX or Parquet"},
	{"render", "", "View or export local rows, with --paged for large files"},
	{"analysis save", "[--mask LABEL] [--ttl DURATION]", "Save stdin privately"},
	{"analysis inspect", "ID", "Show metadata"},
	{"analysis read", "ID", "Read saved rows"},
	{"analysis delete", "ID", "Delete by ID"},
	{"analysis prune", "", "Purge expired results"},
	{"open", "ID", "Browse saved rows offline"},
	{"workbook", "-f PLAN --xlsx FILE", "Combine local results as ordered XLSX sheets"},
	{"stats", "", "Summarize local columns offline"},
	{"stats query", "[SQL]", "Stream column statistics from a read-only query"},
	{"sql", "[SQL]", "Highlight SQL offline with line numbers"},
}

const defaultLimit = 200
const maxQueryLimit = 10000

// guide exposes the same commands and flags as the terminal help without
// requiring a client to parse columns or know the installed version.
func guide(f *pflag.FlagSet, version string) any {
	flags := map[string]any{}
	f.VisitAll(func(flag *pflag.Flag) {
		if flag.Hidden {
			return
		}
		flags[flag.Name] = map[string]string{"type": flag.Value.Type(), "default": flag.DefValue, "description": flag.Usage}
	})
	return map[string]any{
		"version": version, "commands": commands, "flags": flags, "drivers": driverInfo(),
		"query_read_only": true, "default_limit": defaultLimit, "mask_suggestions": maskSuggestionGuide(),
		"task_help":    taskGuide(version),
		"capabilities": "Use capabilities --json offline. Pass --conn NAME for driver support or match the MCP launch flags for tool grants. Database privileges remain unknown.",
		"setup":        setupGuide(),
		"schedule":     scheduleGuide(),
		"doctor":       doctorGuide(),
		"clients":      clientGuide(),
		"explain":      explainGuide(),
		"report":       reportGuide(),
		"contract":     contractGuide(),
		"batch":        batchGuide(),
		"file_receipt": receiptGuide(),
		"render":       renderGuide(),
		"analysis":     analysisGuide(),
		"chart":        chartGuide(),
		"workbook":     workbookGuide(),
		"stats":        statsGuide(),
		"diff":         diffGuide(),
		"watch":        watchGuide(),
		"workflow":     []string{"ping", "schemas", "tables SCHEMA", "describe SCHEMA TABLE", "query --limit 20"},
		"foreign_keys": "Pair columns with target_columns by index. Preserve object names and case from the catalog.",
		"query_result": map[string]string{"columns": "ordered names", "rows": "arrays of text or null", "row_count": "returned rows", "truncated": "more rows exist"},
		"query_budget": map[string]string{
			"usage": queryBudgetHelp, "limited_by": queryBudgetResult,
			"example": "lazydb --demo query 'SELECT id FROM orders ORDER BY id' --budget 150 --json",
		},
		"query_paging": map[string]any{
			"start": "--page", "continue": "--page-token", "result": "next_page_token when truncated",
			"max_limit": db.MaxPageSize, "lifetime_seconds": int(db.PageLifetime.Seconds()),
			"shape":   "SELECT columns FROM schema.table ORDER BY columns ending with the full non-null primary key. No other clauses.",
			"example": "lazydb --demo query --page --limit 2 'SELECT id, status FROM orders ORDER BY status, id'",
		},
		"exit_codes":     map[string]string{"0": "success", "1": "runtime error", "2": "usage error"},
		"error_codes":    errcode.Codes(),
		"error_recovery": "See error.recovery.next on CLI stderr and _meta.error.recovery.next on MCP tool failures. Never replay an uncertain export. Use scoped help for the CLI error schema.",
		"templates":      templateGuide(),
		"mcp": map[string]any{
			"activity":            activityHelp,
			"approvals":           "Operator only. Start lazydb approvals DIR in a separate terminal and add --require-approval DIR to mcp to gate query and run_report. Required for propose_export. Each call needs a fresh decision.",
			"grant":               "Use grants create, list and revoke locally. mcp --grant ID pins one non-production profile and the chosen tools or export scope. Optional --total-calls, --total-rows, --total-bytes and --total-exports are shared until expiry or revocation.",
			"agent_session":       "Preview agent session --conn NAME --task ID --ttl DURATION offline. Defaults to ping with per-call and task limits. Repeat with --apply for stdio launch, status and revoke commands.",
			"policy":              "mcp --policy FILE requires an exact saved profile name and explicit tool grants. Client aliases are not expanded.",
			"restrict":            "Use mcp restrict CLIENT with a recipe and an approved --discovery file to intersect grants offline. Review before saving. Catalog scope never restricts raw SQL.",
			"discovery":           "mcp --discovery FILE enables offline list_connections. Pass an exact public name as connection on every other call and use only its listed tools.",
			"opt_in_report_tools": []string{"list_reports", "describe_report", "run_report", mcpserver.SQLExportTool},
			"propose_export":      "Grant only --tool propose_export --allow-sql with --output-dir, --output-format and --mask. Submit sql. Each approved export returns a receipt.",
			"export_recovery":     mcpRecoveryHelp,
			"run_report":          "Use an approved name and params as NAME=VALUE strings. The operator sets masks, files and limits.",
		},
		"dashboard":    dashboardGuide(),
		"report_theme": reportThemeGuide(),
		"audit":        auditHelp,
	}
}

type options struct {
	window                               windowOptions
	bundle                               bundleOptions
	batch                                batchOptions
	compare                              reportCompareOptions
	quality                              deliveryQuality
	receipts                             receiptOptions
	grant                                grantOptions
	chart                                chart.Spec
	maskArgs                             []string
	mask                                 export.Mask
	suggestions                          suggestionOptions
	input                                string
	clientProfiles                       []string
	stats                                statsOptions
	secretRef                            string
	opFields                             secretref.OPFields
	reviewID                             string
	watchProfile                         *config.Connection
	keyring                              bool
	client                               string
	sshEndpoint, knownHosts              string
	name, dsn, file, format, sqlite, env string
	policyPath, discoveryPath            string
	approvalDir, inboxDir                string
	pdfPath                              string
	csvPath, htmlPath, xlsxPath, title   string
	reportThemePath                      string
	manifestPath                         string
	requiredMasks                        []string
	deliveryMasks                        []int
	reviewDelivery                       bool
	reportTheme                          *export.ReportTheme
	contractPath                         string
	contract                             *contract.Contract
	parquetPath                          string
	requireComplete                      bool
	demo, yes, production                bool
	ping                                 bool
	limit                                int
	page                                 bool
	pageToken                            string
	table                                string
	budget                               int
	glossary                             string
	annotationsPath                      string
	snapshotPath, sincePath              string
	annotations                          catalog.Annotations
	depth                                int
	keys                                 []string
	from, to                             string
	interactive, paged                   bool
	interval, timeout                    time.Duration
	json, help, brief, version           bool
	dryRun, apply                        bool
	params                               []string
	presetName                           string
	outputDir                            string
	outputFormats                        []string
}

func (o *options) flags() *pflag.FlagSet {
	f := pflag.NewFlagSet("lazydb", pflag.ContinueOnError)
	f.SetOutput(io.Discard)
	o.window.flags(f)
	o.receipts.flags(f)
	o.bundle.flags(f)
	o.grant.flags(f)
	o.batch.flags(f)
	o.compare.flags(f)
	o.quality.flags(f)
	o.suggestions.flags(f)
	f.StringVar(&o.approvalDir, "require-approval", "", "Require a terminal decision per query, run_report or propose_export in mcp, or inspect that requirement with capabilities")
	f.StringVar(&o.inboxDir, "approvals", "", "Activity only: host the approval inbox in an existing private absolute directory on Linux or macOS")
	f.StringVar(&o.chart.Kind, "chart", "", "Plot render or report rows in terminal or --html (line, bar or auto, 200 rows by default, 500 max)")
	f.StringVar(&o.chart.X, "x", "", "Exact label column for --chart line or bar")
	f.StringVar(&o.chart.Y, "y", "", "Exact numeric column for --chart line or bar")
	f.StringVar(&o.chart.Unit, "unit", "", "Display unit for --chart values")
	f.StringArrayVar(&o.maskArgs, "mask", nil, "Redact columns in diff query, report, batch report, batch deliver, grants create, render, analysis save or every workbook sheet, omit from stats (comma-separated, repeatable, case-insensitive)")
	f.StringVar(&o.name, "conn", "", "Saved connection name or explicit CLIENT/ALIAS from lazydb clients --json")
	f.StringArrayVar(&o.clientProfiles, "profile", []string{}, "Exact ungrouped connection name for clients add (repeatable)")
	f.StringVar(&o.discoveryPath, "discovery", "", "TOML allowlist of public connection names and separate grants for each saved profile in mcp, mcp restrict, capabilities or agent init")
	f.StringVar(&o.policyPath, "policy", "", "TOML policy fixing the saved profile, tools, catalog and report names for mcp, capabilities or agent init")
	f.StringVar(&o.dsn, "dsn", "", "Database URL (or set LAZYDB_DSN)")
	f.StringVar(&o.sqlite, "sqlite", "", "Open an existing SQLite file")
	f.BoolVar(&o.demo, "demo", false, "Use the built-in read-only sample database")
	f.BoolVar(&o.ping, "ping", false, "Check connectivity with doctor and one explicit target")
	o.opFlags(f)
	f.StringVar(&o.reviewID, "review-id", "", "ID from the offline connections import-op or mcp restrict dry run, required with --apply")
	f.StringVar(&o.secretRef, "secret-ref", "", "Public reference to a server URL for connections add ("+strings.Join(secretref.Formats(), ", ")+")")
	f.StringVar(&o.client, "client", "", "Existing client name for connections add or render --html. For agent init choose codex or claude")
	f.StringVar(&o.env, "env", "", "Variable name for connections add")
	f.StringVar(&o.sshEndpoint, "ssh", "", "SSH agent jump host USER@HOST[:PORT] for connections add")
	f.StringVar(&o.knownHosts, "ssh-known-hosts", "", "Absolute known_hosts file for --ssh (default ~/.ssh/known_hosts)")
	f.BoolVar(&o.keyring, "keyring", false, "Use the OS keyring for connections add or migrate")
	f.BoolVar(&o.production, "production", false, "Require TUI confirmation for a new profile (connections add)")
	f.BoolVar(&o.yes, "yes", false, "Confirm profile removal, migration, receipts clear or incremental report reset")
	f.StringVarP(&o.file, "file", "f", "", "MCP restriction recipe, schedule or workbook plan, SQL, render or stats input, dashboard or report package layout or connections import manifest (stdin via - for SQL, render or import)")
	f.StringVar(&o.input, "input", "json", "Row format (json, jsonl or csv, also parquet for render --paged)")
	f.StringArrayVar(&o.stats.columns, "column", nil, "Exact column label for stats or render --paged (repeatable, defaults to all)")
	f.StringArrayVar(&o.stats.metrics, "metrics", nil, "Comma-separated stats metrics (default all except distribution): "+strings.Join(statsMetrics, ", "))
	f.StringVar(&o.csvPath, "csv", "", "New CSV file for report or render")
	f.StringVar(&o.pdfPath, "pdf", "", "New paginated PDF file for report or render")
	f.StringVar(&o.htmlPath, "html", "", "New standalone HTML file for report, render or dashboard")
	f.StringVar(&o.xlsxPath, "xlsx", "", "New XLSX file for report, render or workbook (literal text by default)")
	f.StringVar(&o.parquetPath, "parquet", "", "New Parquet file with nullable text and binary columns for report or render")
	f.BoolVar(&o.requireComplete, "require-complete", false, "Reject incomplete or unknown results with report, report run, batch report or render. Always enabled for report deliver and batch deliver")
	f.StringVar(&o.title, "title", "", "Title for --pdf and --html")
	f.StringVar(&o.reportThemePath, "report-theme", "", "Local version 1 JSON theme for HTML from report, batch or render. Overrides preset and client themes")
	f.StringVar(&o.contractPath, "contract", "", "Validate masked rows with a local version 1 or 2 JSON contract on report, report run, report deliver or render")
	f.StringVar(&o.manifestPath, "manifest", "", "New delivery manifest beside all report or report run files for offline verification")
	f.StringArrayVar(&o.requiredMasks, "require-mask", nil, "Require a declared zero-based masked column index in report verify, report deliver or batch deliver (repeatable)")
	f.BoolVar(&o.reviewDelivery, "review", false, "Inspect the staged masked CSV or HTML in a terminal before confirming report deliver")
	f.StringVar(&o.format, "format", "", "table, json, csv (query) or markdown (context with --budget)")
	f.BoolVar(&o.json, "json", false, "Shorthand for --format json")
	f.IntVar(&o.limit, "limit", defaultLimit, "Maximum rows, catalog results or task help matches (1–10000 unless otherwise specified)")
	f.BoolVar(&o.page, "page", false, "Page a single-table SELECT in JSON with ORDER BY ending in the full primary key (--limit 1–200)")
	f.StringVar(&o.pageToken, "page-token", "", "Continue query with next_page_token, identical SQL and connection within 15 minutes (implies --page)")
	f.DurationVar(&o.timeout, "timeout", 15*time.Second, "CLI connection and query deadline")
	f.StringVar(&o.table, "table", "", "Start context at this exact table name")
	f.IntVar(&o.budget, "budget", 0, "Estimated token limit for query (JSON) or context --table or --glossary (JSON or Markdown), one token per UTF-8 byte")
	f.StringVar(&o.glossary, "glossary", "", fmt.Sprintf("Search visible business terms with context --annotations FILE --budget N (up to %d characters)", catalog.MaxGlossaryTerm))
	f.StringVar(&o.annotationsPath, "annotations", "", "Local JSON descriptions, sensitivity labels and business glossary for context --budget (1 MiB maximum)")
	f.StringVar(&o.snapshotPath, "snapshot", "", "Save a new private context baseline (JSON output, up to 1 MiB of metadata)")
	f.StringVar(&o.sincePath, "since", "", "Return context changes since a matching local snapshot (JSON output)")
	f.IntVar(&o.depth, "depth", 1, fmt.Sprintf("Relationship depth for context --table (0–%d)", catalog.MaxDepth))
	f.StringArrayVar(&o.keys, "key", nil, "Exact diff, report compare, report deliver or watch key column, repeat for a composite key")
	f.DurationVar(&o.interval, "interval", 0, "Required watch delay after each refresh (1s to 1h)")
	f.StringVar(&o.from, "from", "", "Exact source connection name for schema or query diff")
	f.StringVar(&o.to, "to", "", "Exact destination connection name for schema or query diff")
	f.BoolVar(&o.paged, "paged", false, "Browse a large local file on demand with render --interactive --file PATH")
	f.BoolVar(&o.interactive, "interactive", false, "Browse render or diff rows in a terminal. Enter opens a record, left/right change rows and / finds a field")
	f.BoolVarP(&o.help, "help", "h", false, "Show this guide")
	f.BoolVar(&o.brief, "brief", false, "Index commands with lazydb help --brief --json")
	f.Lookup("brief").Hidden = true // Keep this help-only switch out of both global guides.
	f.BoolVar(&o.version, "version", false, "Show build version")
	f.BoolVar(&o.dryRun, "dry-run", false, "Plan mcp restrict, connections import, connections import-op, batch report, batch deliver, report incremental, report deliver, report package, report or report run offline without connecting or writing files. Use report preview for a live sample")
	f.BoolVar(&o.apply, "apply", false, "Save a reviewed MCP restriction or validated profile import, write agent init files, create an agent session grant or install a verified standalone update")
	f.StringArrayVar(&o.params, "param", nil, "Bind NAME=VALUE for report preview, report compare, report run, report deliver, report incremental, report package, batch report, batch deliver or dashboard (repeat once per name)")
	f.StringVar(&o.presetName, "preset", "", "Use a named report preset instead of a template name. Preview and run require an explicit target. --mask adds columns")
	f.StringVar(&o.outputDir, "output-dir", "", "Existing private directory for mcp restrict, project directory for agent init, or directory for batch deliver, report run or batch report with --preset or --output-format. For grants create use a private absolute directory")
	f.StringArrayVar(&o.outputFormats, "output-format", nil, "File format for report deliver, report run, batch report or batch deliver --output-dir ("+strings.Join(reportFormats, ", ")+"), receipts list (also json, markdown and zip) or grants create ("+strings.Join(mcpserver.ReportFormats(), ", ")+"). Repeat once per format")
	return f
}

func usage(f *pflag.FlagSet) string {
	var b strings.Builder
	b.WriteString("lazydb  ·  SQL for terminals and agents\n\n  lazydb [--demo | --conn NAME | --dsn URL | --sqlite FILE]\n  lazydb COMMAND [arguments] [flags]\n\n")
	for _, cmd := range commands {
		fmt.Fprintf(&b, "  %-27s %s\n", cmd.Name+" "+cmd.Args, cmd.Description)
	}
	b.WriteString("\nUse " + taskHelpSyntax + " to list tasks or find operations offline.\n")
	b.WriteString("Use " + scopedHelpSyntax + " for flags and JSON schemas.\n")
	b.WriteString("\n" + f.FlagUsages() + "\n" + auditHelp + "\n")
	b.WriteString("Use lazydb drivers for URLs. Piped database results default to JSON.\n\n  lazydb --demo\n  lazydb --demo describe orders --json\n  lazydb --demo query 'SELECT * FROM orders' --limit 3\n  lazydb connections add dev --env DATABASE_URL\n  lazydb --conn dev tables --json\n  lazydb sql -f report.sql\n")
	return b.String()
}

func isTerminal(f any) bool {
	file, ok := f.(*os.File)
	return ok && term.IsTerminal(file.Fd())
}

func (o *options) validate(f *pflag.FlagSet, interactive bool) error {
	cmd := f.Arg(0)
	if isReportPackage(f) {
		return o.validatePackage(f)
	}
	if isReportDeliver(f) {
		return o.validateDelivery(f)
	}
	if isReportCompare(f) {
		return o.validateReportCompare(f)
	}
	if cmd == "activity" {
		if f.NArg() != 1 || !interactive || f.NFlag() != 0 && (f.NFlag() != 1 || o.inboxDir == "") {
			return errActivityUsage
		}
		return nil
	}
	if cmd == "approvals" {
		if !interactive || f.NFlag() != 0 || f.NArg() != 2 || f.Arg(1) == "" {
			return errors.New("use lazydb approvals DIR with terminal input and output")
		}
		return nil
	}
	if f.Changed("require-approval") && (cmd != "mcp" || o.approvalDir == "" || !o.demo && o.name == "" && o.policyPath == "" && o.discoveryPath == "" && o.grant.id == "") {
		return errors.New("use mcp --require-approval DIR with --demo, --conn, --policy, --discovery or --grant")
	}
	if f.Changed("paged") && cmd != "render" || o.paged && (!o.interactive || o.file == "" || o.file == "-") {
		return errors.New("use --paged with render --interactive --file PATH and a local regular file")
	}
	if err := o.validateBudget(f); err != nil {
		return err
	}
	if isIncremental(f) {
		return o.validateIncremental(f)
	}
	if cmd == "batch" {
		return o.validateBatch(f)
	}
	if cmd == "grants" || grantFlags(f) {
		return o.validateGrant(f)
	}
	if f.Changed("client") && (o.client == "" || !(cmd == "connections" && f.Arg(1) == "add" || cmd == "render" && o.htmlPath != "")) {
		return errors.New("use --client NAME with connections add or render --html FILE and an existing client")
	}
	if reportDiscovery(f) {
		cmd += " " + f.Arg(1)
	}
	if cmd == "connections" && (f.Arg(1) == "import" || f.Arg(1) == "import-op") {
		return o.validateProfileImport(f)
	}
	if cmd == "connections" && f.Arg(1) == "op-list" {
		return o.validateOPList(f)
	}
	if f.Changed("dry-run") && (cmd != "report" || f.Arg(1) == "preview") {
		return errors.New("--dry-run requires mcp restrict, connections import, connections import-op, report, report run, report deliver, report incremental, report package, batch report or batch deliver")
	}
	if f.Changed("discovery") && (cmd != "mcp" || o.discoveryPath == "" || o.discoveryPath == "-" ||
		f.Changed("policy") || f.Changed("conn") || f.Changed("dsn") || f.Changed("sqlite") || f.Changed("demo")) {
		return errors.New("use mcp --discovery FILE without --policy or other database targets")
	}
	if f.Changed("policy") && (cmd != "mcp" || o.policyPath == "" || o.policyPath == "-" ||
		f.Changed("conn") || f.Changed("dsn") || f.Changed("sqlite") || f.Changed("demo")) {
		return errors.New("use mcp --policy FILE without other database targets")
	}
	if o.json && o.format != "" && o.format != "json" {
		return errors.New("--json conflicts with --format")
	}
	if f.Changed("page") || f.Changed("page-token") {
		if cmd != "query" || o.format != "" && o.format != "json" || o.limit < 1 || o.limit > db.MaxPageSize {
			return errors.New("use --page or --page-token with query, JSON output and --limit between 1 and 200")
		}
		if f.Changed("page-token") && (o.pageToken == "" || !o.page) {
			return errors.New("provide a non-empty --page-token without --page=false")
		}
	}
	if isQueryDiff(f) {
		return o.validateQueryDiff(f)
	}
	if f.Changed("from") || f.Changed("to") {
		return o.validateSchemaDiff(f)
	}
	if cmd == "dashboard" {
		return o.validateDashboard(f)
	}
	if cmd == "workbook" {
		return o.validateWorkbook(f)
	}
	if f.Changed("input") && cmd != "render" && cmd != "diff" && cmd != "stats" {
		return errors.New("--input requires render, stats or diff")
	}
	if cmd != "stats" && (f.Changed("column") && !o.paged || f.Changed("metrics")) {
		return errors.New("--metrics requires stats, --column requires stats or render --paged")
	}
	if f.Changed("input") && o.input != "json" && o.input != "jsonl" && o.input != "csv" && !(o.paged && o.input == "parquet") {
		return errors.New("expected --input json, jsonl or csv, or parquet with render --paged")
	}
	if f.Changed("interval") && cmd != "watch" {
		return errors.New("--interval requires watch")
	}
	if f.Changed("key") && cmd != "diff" && cmd != "watch" {
		return errors.New("--key requires diff, report compare, report deliver or watch")
	}
	if f.Changed("interactive") && cmd != "diff" && cmd != "render" {
		return errors.New("--interactive requires render or diff")
	}
	if o.interactive && (o.json || o.format == "json") {
		return errors.New("--interactive conflicts with JSON output")
	}
	if err := o.validateChart(f, cmd); err != nil {
		return err
	}
	fileFlags := slices.ContainsFunc(reportFormats, f.Changed) || f.Changed("title")
	if fileFlags && cmd != "report" && cmd != "render" {
		return errors.New("use report or render for file outputs, workbook for --xlsx or dashboard for --html")
	}
	if f.Changed("output-dir") || f.Changed("output-format") {
		if err := o.validateReportDirectory(f); err != nil {
			return err
		}
	} else if cmd == "report" && f.Arg(1) == "preview" {
		if fileFlags || o.chart.Kind != "" {
			return errors.New("report preview cannot write files or use --title or --chart")
		}
		if f.Changed("limit") && o.limit > maxPreviewLimit {
			return fmt.Errorf("report preview requires --limit between 1 and %d", maxPreviewLimit)
		}
	} else if cmd == "report" || fileFlags {
		seen := make(map[string]bool)
		for _, name := range reportFormats {
			if !f.Changed(name) {
				continue
			}
			path := f.Lookup(name).Value.String()
			if path == "" || path == "-" || seen[path] {
				return errors.New("choose distinct, new report files on disk")
			}
			seen[path] = true
		}
		if !o.writesFiles() && o.chart.Kind == "" && !o.suggestions.review {
			return errors.New("choose at least one of --csv FILE, --pdf FILE, --html FILE, --xlsx FILE or --parquet FILE")
		}
		if f.Changed("title") && o.pdfPath == "" && o.htmlPath == "" {
			return errors.New("--title requires --pdf or --html")
		}
	}
	switch o.format {
	case "", "table", "json", "markdown":
	case "csv":
		if cmd != "query" {
			return errors.New("CSV is available for query only")
		}
	default:
		return errors.New("expected --format table, json, csv or markdown")
	}
	if o.timeout <= 0 || o.limit < 1 {
		return errors.New("--timeout and --limit must be positive")
	}
	if cmd != "report" && cmd != "render" && cmd != "diff" && cmd != "stats" && cmd != "watch" && f.Changed("limit") && (o.limit > maxQueryLimit || cmd != "query" && cmd != "context" && cmd != "search") {
		return errors.New("use --limit between 1 and 10000 on supported commands")
	}
	targets := 0
	if f.Changed("table") || f.Changed("depth") {
		if cmd != "context" || o.table == "" || o.depth < 0 || o.depth > catalog.MaxDepth {
			return fmt.Errorf("use context --table NAME with optional --depth between 0 and %d", catalog.MaxDepth)
		}
	}
	for _, flag := range []string{"conn", "dsn", "sqlite"} {
		if f.Changed(flag) {
			if f.Lookup(flag).Value.String() == "" {
				return fmt.Errorf("--%s cannot be empty", flag)
			}
			targets++
		}
	}
	if o.demo {
		targets++
	}
	if targets > 1 {
		return errors.New("choose one target from --conn, --dsn, --sqlite or --demo")
	}
	if f.Changed("ping") && cmd != "doctor" {
		return errors.New("--ping requires doctor")
	}
	if cmd == "connections" && targets > 0 && !(o.sqlite != "" && f.Arg(1) == "add") {
		return errors.New("use connections add NAME with --env, --keyring, --secret-ref, --op-item or --sqlite")
	}
	if f.Changed("secret-ref") && (cmd != "connections" || f.Arg(1) != "add" || o.secretRef == "" ||
		f.Changed("env") || f.Changed("keyring") || targets > 0) {
		return errors.New("use --secret-ref REF as the only source with connections add")
	}
	if f.Changed("keyring") && (cmd != "connections" || f.Arg(1) != "add" && f.Arg(1) != "migrate" || targets > 0 || f.Changed("env")) {
		return errors.New("use --keyring alone with connections add or migrate")
	}
	if f.Changed("production") && !(cmd == "connections" && f.Arg(1) == "add") {
		return errors.New("--production requires connections add")
	}
	if f.Changed("env") && !(cmd == "connections" && f.Arg(1) == "add") {
		return errors.New("--env requires connections add")
	}
	if f.Changed("ssh") || f.Changed("ssh-known-hosts") {
		if cmd != "connections" || f.Arg(1) != "add" || f.NArg() != 3 || o.sshEndpoint == "" ||
			o.sqlite != "" || (!o.keyring && o.env == "" && o.secretRef == "" && o.opFields.Item == "") || f.Changed("ssh-known-hosts") && o.knownHosts == "" {
			return errors.New("use connections add NAME with --env, --secret-ref, --op-item or --keyring and --ssh USER@HOST[:PORT] [--ssh-known-hosts FILE]")
		}
	}
	if o.yes && !(cmd == "connections" && (f.Arg(1) == "remove" || f.Arg(1) == "migrate")) {
		return errors.New("--yes requires connections remove or migrate")
	}
	if o.file != "" && cmd != "sql" && cmd != "query" && cmd != "explain" && cmd != "report" && cmd != "render" && cmd != "stats" && cmd != "watch" {
		return errors.New("--file requires sql, query, explain, report, render, workbook, dashboard, stats or watch")
	}
	if f.Changed("param") && !executesTemplate(f) {
		return errors.New("--param requires report preview, report compare, report run, report deliver, report incremental, dashboard, batch report or batch deliver")
	}
	switch cmd {
	case "":
		if o.format != "" || !interactive {
			return errors.New("specify a command, or use --help")
		}
	case "stats":
		if f.Changed("file") && o.file == "" {
			return errors.New("--file cannot be empty")
		}
		if f.Arg(1) == "query" {
			if f.Changed("input") || f.NArg() > 3 || f.NArg() == 3 && (o.file != "" || strings.TrimSpace(f.Arg(2)) == "") {
				return errors.New("use stats query with one SQL argument, --file or stdin and no --input")
			}
		} else if f.NArg() != 1 || targets != 0 || f.Changed("timeout") {
			return errors.New("stats reads offline data, use stats query for SQL with a database target")
		}
	case "render":
		if o.interactive && fileFlags {
			return errors.New("--interactive cannot write report files")
		}
		if targets != 0 || f.NArg() != 1 || f.Changed("timeout") || f.Changed("file") && o.file == "" {
			return errors.New("use render with stdin or --file and no database target or timeout")
		}
	case "config":
		if targets > 0 || f.NArg() != 2 || (f.Arg(1) != "path" && f.Arg(1) != "check") {
			return errors.New("usage: lazydb config path|check")
		}
	case "doctor":
		if f.NArg() != 1 || o.ping != (targets == 1) || !o.ping && f.Changed("timeout") {
			return errors.New("use doctor offline or doctor --ping with exactly one of --conn, --dsn, --sqlite or --demo and optional --timeout")
		}
	case "connections":
	case "drivers", "ping", "databases", "schemas":
		if f.NArg() != 1 {
			return fmt.Errorf("%s takes no arguments", cmd)
		}
	case "completion":
		if f.NArg() != 2 || targets != 0 || o.json || o.format != "" {
			return errors.New("usage: lazydb completion bash|zsh|fish")
		}
	case "watch":
		return o.validateWatch(f)
	case "diff":
		if targets != 0 || f.Changed("timeout") || f.Changed("file") {
			return errors.New("diff takes two input paths and no database target, --file or timeout")
		}
		if f.NArg() != 3 || f.Arg(1) == "" || f.Arg(2) == "" || len(o.keys) == 0 {
			return errors.New("usage: lazydb diff BEFORE AFTER --key COLUMN [--key COLUMN ...]")
		}
		if f.Arg(1) == "-" && f.Arg(2) == "-" {
			return errors.New("only one diff input can use stdin")
		}
	case "mcp":
		if f.NArg() != 1 || o.json || o.format != "" {
			return errors.New("usage: lazydb mcp with a database target and no output format")
		}
	case "join":
		if f.NArg() != 3 && f.NArg() != 4 {
			return errors.New("usage: lazydb join [schema] FROM TO")
		}
	case "tables", "context":
		if f.NArg() > 2 {
			return fmt.Errorf("usage: lazydb %s [schema]", cmd)
		}
	case "search":
		if f.NArg() < 2 || f.NArg() > 3 || strings.TrimSpace(f.Arg(f.NArg()-1)) == "" || f.Arg(1) == "" {
			return errors.New("usage: lazydb search [schema] TERM")
		}
	case "describe":
		if f.NArg() < 2 || f.NArg() > 3 {
			return errors.New("usage: lazydb describe [schema] table")
		}
	case "clients", "report list", "report presets", "report describe":
		var extra bool
		f.Visit(func(flag *pflag.Flag) {
			if flag.Name != "format" && flag.Name != "json" && flag.Name != "preset" && flag.Name != "profile" {
				extra = true
			}
		})
		if cmd == "clients" {
			list := f.NArg() == 1 || f.NArg() == 2 && f.Arg(1) != ""
			if extra || !list && !addingClient(f) {
				return errors.New("use clients [NAME] or clients add NAME [--profile NAME]... with --format or --json")
			}
			break
		}
		want := 2
		if cmd == "report describe" && o.presetName == "" {
			want++
		}
		if extra || f.NArg() != want {
			return errors.New("use report list, report presets or report describe (NAME | --preset NAME) with only --format or --json")
		}
	case "query", "explain", "sql", "report":
		if (cmd == "explain" || o.dryRun) && f.Changed("file") && o.file == "" {
			return errors.New("--file requires a path or - for stdin")
		}
		if executesTemplate(f) {
			if o.presetName == "" && f.NArg() != 3 || f.Changed("file") {
				return fmt.Errorf("usage: lazydb report %s (NAME | --preset NAME) [--param NAME=VALUE]... without --file", f.Arg(1))
			}
			if (f.Arg(1) == "preview" || o.presetName != "" && !o.dryRun) && targets == 0 {
				return fmt.Errorf("report %s requires --conn, --dsn, --sqlite or --demo", f.Arg(1))
			}
			break
		}
		if f.NArg() > 2 || (o.file != "" && f.NArg() == 2) {
			return errors.New("supply one SQL argument or --file, not both")
		}
		if f.NArg() == 2 && strings.TrimSpace(f.Arg(1)) == "" {
			return errors.New("empty SQL argument")
		}
	default:
		return fmt.Errorf("unknown command %q, see lazydb --help", cmd)
	}
	return nil
}

// Run returns 0 on success, 2 for usage errors and 1 for other failures.
func Run(ctx context.Context, version string, args []string, in io.Reader, out, stderr io.Writer) (code int) {
	var o options
	f := o.flags()
	var duplicate string
	err := f.ParseAll(args, func(flag *pflag.Flag, value string) error {
		// Every command rejects ambiguous --conn selections, even if a
		// later repeated flag would normally be allowed.
		if _, repeatable := flag.Value.(pflag.SliceValue); flag.Changed && !repeatable && duplicate != "conn" {
			duplicate = flag.Name
		}
		err := f.Set(flag.Name, value)
		if flag.Name == "budget" && err != nil {
			return errors.New("expected a positive integer for --budget")
		}
		return err
	})
	cmd := f.Arg(0)
	if f.Changed("brief") || err != nil && slices.ContainsFunc(args, isBriefFlag) {
		// Allow only --brief and one explicit JSON selector.
		if err != nil || duplicate != "" || cmd != "help" || f.NArg() != 1 ||
			!o.brief || f.NFlag() != 2 || !o.json && o.format != "json" {
			return report(stderr, true, 2, errors.New("expected lazydb help --brief --json"))
		}
		return output(out, stderr, briefGuide(version))
	}
	if cmd == "help" && f.Arg(1) == "task" {
		return o.taskHelp(f, version, err != nil || duplicate != "", out, stderr)
	}
	if err != nil && cmd == "" && slices.Contains(args, "help") && slices.Contains(args, "task") {
		return report(stderr, true, 2, errTaskHelpUsage)
	}
	// Keep inspection outside audit and target setup, even when flag parsing
	// stops on a value containing a path or credential before the command.
	if err != nil && (cmd == "capabilities" || cmd == "" && slices.Contains(args, "capabilities")) {
		return report(stderr, true, 2, errCapabilitiesUsage)
	}
	if cmd == "capabilities" && !o.help && !o.version {
		return o.capabilities(ctx, f, duplicate, version, out, stderr)
	}
	// Restriction plans must never reach MCP startup, resolve targets or
	// create audit files, even if parsing failed before --dry-run.
	if err != nil && slices.Contains(args, "mcp") && slices.Contains(args, "restrict") {
		return report(stderr, o.json || o.format == "json" || !isTerminal(out), 2, errMCPRestrictUsage)
	}
	if cmd == "mcp" && f.Arg(1) == "restrict" && !o.help && !o.version {
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
		defer stop()
		return o.mcpRestrict(ctx, f, duplicate, out, stderr)
	}
	contextSnapshot := f.Changed("snapshot") || f.Changed("since")
	if contextSnapshot && !o.help && !o.version && cmd != "help" && (err != nil || o.invalidContextSnapshot(f, duplicate)) {
		return report(stderr, o.json || o.format == "json" || !isTerminal(out), 2, errContextUsage)
	}
	if err != nil && (cmd == "schedule" || cmd == "" && slices.Contains(args, "schedule")) {
		return report(stderr, o.json || o.format == "json" || !isTerminal(out), 2, errScheduleUsage)
	}
	// Setup has no target or audit side effects. Reject malformed flags
	// without quoting potentially private input from the parser.
	if err != nil && (cmd == "setup" || cmd == "" && slices.Contains(args, "setup")) {
		return report(stderr, o.json || o.format == "json" || !isTerminal(out), 2, errSetupUsage)
	}
	if cmd == "setup" && !o.help && !o.version {
		return o.setup(ctx, f, duplicate, in, out, stderr)
	}
	// Agent setup is offline and a preview must not create even an audit file.
	if err != nil && (cmd == "agent" || cmd == "" && slices.Contains(args, "agent")) {
		if f.Arg(1) == "session" || slices.Contains(args, "session") {
			return report(stderr, o.json || o.format == "json" || !isTerminal(out), 2, errAgentSessionUsage)
		}
		return report(stderr, o.json || o.format == "json" || !isTerminal(out), 2, errAgentInitUsage)
	}
	if cmd == "agent" && !o.help && !o.version {
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
		defer stop()
		if f.Arg(1) == "session" {
			return o.agentSession(ctx, f, duplicate, out, stderr)
		}
		return o.agentInit(ctx, f, duplicate, out, stderr)
	}
	// Like the browser, draft gives Bubble Tea ownership of SIGINT and
	// never enters the CLI query or audit paths.
	if err != nil && (cmd == "draft" || cmd == "" && slices.Contains(args, "draft")) {
		return report(stderr, o.json || o.format == "json" || !isTerminal(out), 2, errDraftUsage)
	}
	if cmd == "draft" && !o.help && !o.version {
		return o.draft(ctx, f, duplicate, in, out, stderr)
	}
	if cmd == "help" && err != nil {
		// Even a malformed path or flag can contain credentials. Parsing may
		// have stopped before --json, so don't echo the parser diagnostic.
		return report(stderr, true, 2, errHelpUsage)
	}
	if cmd == "help" && !o.help && !o.version && f.NArg() > 1 && (o.json || o.format == "json") {
		return scopedHelp(f, version, duplicate, out, stderr)
	}
	importOP := cmd == "connections" && f.Arg(1) == "import-op"
	listOP := cmd == "connections" && f.Arg(1) == "op-list"
	importing := importOP || cmd == "connections" && f.Arg(1) == "import"
	if err != nil || (cmd == "report" || cmd == "batch" || importing) && !o.dryRun {
		// Fail before audit setup even if parsing stopped before --dry-run.
		requested, format := dryRunFlags(f, args)
		if (cmd == "batch" || cmd == "" && slices.Contains(args, "batch")) && (err != nil || requested) {
			return report(stderr, format == "json" || format == "" && !isTerminal(out), 2, batchUsage(f))
		}
		if importOP && requested || err != nil && slices.Contains(args, "connections") && (slices.Contains(args, "import-op") || slices.Contains(args, "op-list")) {
			return report(stderr, format == "json" || format == "" && !isTerminal(out), 2, errOPUsage)
		}
		if importing && requested || err != nil && slices.Contains(args, "connections") && slices.Contains(args, "import") {
			machine := format == "json" || format == "" && !isTerminal(out)
			return report(stderr, machine, 2, errProfileImportUsage)
		}
		if requested {
			machine := format == "json" || format == "" && !isTerminal(out)
			return report(stderr, machine, 2, errors.New("invalid report flag or missing value, see lazydb --help"))
		}
	}
	// Bubble Tea owns SIGINT in the browser. Its handler steps aside while
	// an external editor has the terminal, so Ctrl+C cancels only the edit.
	if cmd != "" {
		var stop context.CancelFunc
		ctx, stop = signal.NotifyContext(ctx, os.Interrupt)
		defer stop()
	}
	op := o.startAudit(stderr, f, err != nil)
	session := ctx
	if cmd == "mcp" {
		session = o.mcpHistory(session, stderr)
	}
	defer func() {
		// Only the caller can cancel the session. Cleanup also cancels
		// the shorter database context, but preserves a fired deadline.
		cause := session.Err()
		if ctx.Err() == context.DeadlineExceeded {
			cause = context.DeadlineExceeded
		}
		op.Finish(cause, code != 0)
	}()
	tty := isTerminal(out)
	if f.Changed("page-token") && !f.Changed("page") {
		o.page = true
	}
	machine := o.json || o.format == "json" || (o.page || f.Changed("budget")) && cmd == "query" || contextSnapshot && cmd == "context" || (!tty && o.format == "" && cmd != "" && cmd != "sql" && !o.help && !o.version)
	if !o.dryRun && o.chart.Kind != "" && !o.writesFiles() && !o.json && o.format == "" {
		machine = false
	}
	fail := func(code int, err error) int {
		return reportFor(stderr, machine, code, err, o.recoveryOperation(cmd))
	}
	if err != nil && (cmd == "analysis" || cmd == "" && slices.Contains(args, "analysis")) {
		return fail(2, errAnalysisUsage)
	}
	if cmd == "analysis" && !o.help && !o.version {
		return o.analysis(ctx, f, duplicate, in, printer{out: out, err: stderr, machine: machine, audit: op, width: 100})
	}
	if err != nil && (cmd == "open" || cmd == "" && slices.Contains(args, "open")) {
		return fail(2, errOpenUsage)
	}
	if cmd == "open" && !o.help && !o.version {
		return o.openAnalysis(ctx, f, duplicate, in, printer{out: out, err: stderr, machine: machine, audit: op})
	}
	if !o.help && !o.version && cmd == "mcp" && f.Arg(1) == "receipt" {
		return o.mcpReceipt(ctx, f, duplicate, err, printer{out: out, err: stderr, machine: machine})
	}
	if f.Changed("approvals") && !o.help && !o.version && (cmd != "activity" || duplicate != "") {
		return fail(2, errActivityUsage)
	}
	if !o.help && !o.version && cmd != "help" {
		if f.Changed("review") && (!isReportDeliver(f) || !o.reviewDelivery || !o.dryRun && (!isTerminal(in) || !isTerminal(stderr))) {
			return fail(2, errors.New("use --review with report deliver and terminal stdin and stderr, or add --dry-run to plan offline"))
		}
		if problem := o.validateRequireComplete(f, args, duplicate); problem != nil {
			return fail(2, problem)
		}
		if problem := o.suggestions.validate(f, args, duplicate, err != nil); problem != nil {
			return fail(2, problem)
		}
		if problem := o.validateQuality(f, args, duplicate, err != nil); problem != nil {
			return fail(2, problem)
		}
		if problem := o.validateContract(f, args, duplicate, err != nil); problem != nil {
			return fail(2, problem)
		}
	}
	if !o.help && !o.version && cmd != "help" && (f.Changed("review-id") && !importOP || duplicate != "" && (importOP || listOP)) {
		return fail(2, errOPUsage)
	}
	// A misplaced --apply must not fall through to implicit help and exit 0.
	if f.Changed("apply") && !o.help && !o.version && cmd != "help" && cmd != "update" {
		if !importing {
			return fail(2, errors.New("--apply requires mcp restrict, connections import, connections import-op, agent init, agent session or update"))
		}
		if duplicate != "" {
			return fail(2, errProfileImportUsage)
		}
	}
	if err != nil {
		if cmd == "activity" || cmd == "" && slices.Contains(args, "activity") {
			return fail(2, errActivityUsage)
		}
		if cmd == "receipts" || cmd == "" && slices.Contains(args, "receipts") {
			return report(stderr, machine || !tty && o.format == "", 2, errReceiptsUsage)
		}
		if cmd == "update" || cmd == "" && slices.Contains(args, "update") {
			return fail(2, errUpdateUsage)
		}
		if slices.Contains(args, "grants") || slices.ContainsFunc(args, func(a string) bool {
			return a == "--grant" || strings.HasPrefix(a, "--grant=") || strings.HasPrefix(a, "--allow-sql=") || strings.HasPrefix(a, "--total-")
		}) {
			return fail(2, errors.New("invalid task grant flag or missing value, see lazydb --help"))
		}
		if slices.ContainsFunc(args, func(a string) bool {
			return a == "--secret-ref" || strings.HasPrefix(a, "--secret-ref=") || strings.HasPrefix(a, "--op-")
		}) {
			return fail(2, errors.New("invalid flag or missing value, see lazydb help connections add --json"))
		}
		if cmd == "clients" || cmd == "" && slices.Contains(args, "clients") {
			return fail(2, errors.New("invalid clients flag or missing value, see lazydb --help"))
		}
		if slices.ContainsFunc(args, func(a string) bool {
			return a == "--require-approval" || strings.HasPrefix(a, "--require-approval=") || a == "--policy" || strings.HasPrefix(a, "--policy=") || a == "--discovery" || strings.HasPrefix(a, "--discovery=")
		}) {
			return fail(2, errors.New("invalid MCP flag or missing value, see lazydb --help"))
		}
		if cmd == "dashboard" || cmd == "" && slices.Contains(args, "dashboard") {
			return fail(2, errors.New("invalid dashboard flag or missing value, see lazydb --help"))
		}
		if cmd == "doctor" || cmd == "" && slices.Contains(args, "doctor") {
			return fail(2, errors.New("invalid doctor flag or missing value, see lazydb --help"))
		}
		if cmd == "diff" || cmd == "" && slices.Contains(args, "diff") {
			return fail(2, errors.New("invalid diff flag or missing value, see lazydb --help"))
		}
		if cmd == "watch" || cmd == "" && slices.Contains(args, "watch") {
			return fail(2, errors.New("invalid watch flag or missing value, see lazydb --help"))
		}
		if cmd == "report" || cmd == "" && slices.Contains(args, "report") {
			return fail(2, errors.New("invalid report flag or missing value, see lazydb --help"))
		}
		// Flag parsing errors can include the value passed to a boolean flag.
		for _, arg := range args {
			if strings.HasPrefix(arg, "--keyring=") {
				return fail(2, errors.New("pass --keyring without a value and enter the URL on stdin"))
			}
			if arg == "--client" || strings.HasPrefix(arg, "--client=") {
				return fail(2, errors.New("invalid --client flag, see lazydb help connections add --json or lazydb help render --json"))
			}
		}
		return fail(2, err)
	}
	if !o.help && cmd != "help" && !o.version && !isIncremental(f) && (f.Changed("lower") || f.Changed("upper") || f.Changed("reset")) {
		return fail(2, errIncrementalUsage)
	}
	// Reject misplaced selectors before a missing command falls back to help.
	if !isReportCompare(f) && !isReportDeliver(f) && !o.help && !o.version && cmd != "help" && reportCompareFlags(f) {
		return fail(2, errors.New("use --period and --value with report compare or report deliver, --before and --after only with report compare"))
	}
	if cmd != "batch" && cmd != "help" && !o.help && !o.version && batchFlags(f) {
		return fail(2, errBatchUsage)
	}
	if f.Changed("profile") && !addingClient(f) && !o.help && !o.version && cmd != "help" {
		return fail(2, errors.New("--profile requires clients add NAME"))
	}
	if o.version {
		if machine {
			return output(out, stderr, map[string]string{"version": version})
		}
		fmt.Fprintln(out, "lazydb", version)
		return 0
	}
	if !o.help && cmd != "help" {
		if cmd == "report" && f.Arg(1) == "verify" {
			return o.verifyReport(ctx, f, duplicate, printer{out: out, err: stderr, machine: machine, audit: op})
		}
		if err := o.validateManifestFlags(f, duplicate); err != nil {
			return fail(2, err)
		}
		if cmd == "report" && f.Arg(1) == "bundle" {
			return o.reportBundle(ctx, f, duplicate, printer{out: out, err: stderr, machine: machine, audit: op})
		}
		if !isReportDeliver(f) && !isReportPackage(f) && slices.ContainsFunc(bundleFlags, f.Changed) {
			return fail(2, errBundleUsage)
		}
		if cmd == "receipts" {
			return o.browseReceipts(ctx, f, duplicate, printer{out: out, err: stderr, machine: machine, audit: op})
		}
		if err := o.validateReceiptFlags(f, duplicate); err != nil {
			return fail(2, err)
		}
		if (cmd == "grants" || grantFlags(f)) && (cmd == "" || duplicate != "") {
			return fail(2, errors.New("specify a grant command and supply each flag once except --tool, --mask and --output-format"))
		}
		if err := o.prepareOPFields(f, duplicate); err != nil {
			return fail(2, err)
		}
	}
	if f.Changed("secret-ref") && !o.help && cmd != "help" && (cmd == "" || duplicate != "") {
		return fail(2, errors.New("use --secret-ref once with connections add NAME"))
	}
	if f.Changed("require-approval") && !o.help && cmd != "help" && (cmd != "mcp" || duplicate != "") {
		return fail(2, errors.New("use --require-approval DIR once with mcp and no duplicate flags"))
	}
	if o.help || cmd == "help" || (cmd == "" && !o.dryRun && !f.Changed("client") && (machine || (!tty && o.format == ""))) {
		if o.json || o.format == "json" {
			return output(out, stderr, guide(f, version))
		}
		fmt.Fprint(out, usage(f))
		return 0
	}
	if duplicate != "" && (duplicate == "conn" || f.Changed("budget") || f.Changed("annotations") || o.dryRun || f.Changed("client") || f.Changed("from") || f.Changed("to") || f.Changed("policy") || f.Changed("discovery") || cmd == "watch" || cmd == "doctor" || cmd == "clients" || cmd == "explain" || cmd == "dashboard" || cmd == "workbook" || cmd == "batch" || reportDiscovery(f) || executesTemplate(f) || isReportPackage(f)) {
		return fail(2, fmt.Errorf("duplicate --%s flag", duplicate))
	}
	if cmd == "update" {
		return o.update(ctx, f, duplicate, version, printer{out: out, err: stderr, machine: machine})
	}
	if cmd == "schedule" {
		return o.schedule(ctx, f, duplicate, printer{out: out, err: stderr, machine: machine, audit: op})
	}
	preset, err := o.preparePreset(f)
	if err != nil {
		return fail(2, err)
	}
	if err := o.validate(f, tty && isTerminal(in)); err != nil {
		return fail(2, err)
	}
	if cmd == "watch" && !tty {
		return fail(2, errors.New("watch requires terminal output"))
	}
	if o.interactive && !tty {
		return fail(2, errors.New("--interactive requires terminal output"))
	}
	if cmd == "stats" {
		if err := o.stats.validate(); err != nil {
			return fail(2, err)
		}
		if !f.Changed("limit") {
			o.limit = 0
		}
	}
	if len(o.maskArgs) > 0 && cmd != "workbook" && cmd != "grants" {
		if cmd != "report" && cmd != "render" && cmd != "stats" && cmd != "batch" && !isQueryDiff(f) {
			return fail(2, errors.New("--mask requires diff query, report, batch report, batch deliver, render, analysis save, workbook or stats"))
		}
		o.mask, err = export.ParseMask(o.maskArgs)
		if err != nil {
			return fail(2, err)
		}
	}
	if o.suggestions.accept {
		o.mask = o.mask.WithSuggestions()
	}
	if f.Changed("contract") {
		o.contract, err = contract.Load(o.contractPath)
		if err != nil {
			return fail(2, err)
		}
	}
	if o.annotationsPath != "" {
		o.annotations, err = loadAnnotations(o.annotationsPath)
		if err != nil {
			return fail(2, err)
		}
	}
	if f.Changed("report-theme") {
		if (o.htmlPath == "" && !slices.Contains(o.outputFormats, "html")) || o.reportThemePath == "" || o.reportThemePath == "-" {
			return fail(2, errors.New("use --report-theme FILE with HTML output from report, batch or render"))
		}
		o.reportTheme, err = export.LoadReportTheme(o.reportThemePath)
		if err != nil {
			return fail(2, err)
		}
	}
	width := 100
	if file, ok := out.(*os.File); ok && tty {
		if w, _, err := term.GetSize(file.Fd()); err == nil && w > 0 {
			width = w
		}
	}
	p := printer{audit: op, out: out, err: stderr, width: width, colors: tty && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb", machine: machine, csv: o.format == "csv"}
	if cmd == "approvals" {
		return p.approvals(ctx, in, f.Arg(1))
	}
	if o.approvalDir != "" {
		parent, closeActivity := o.startActivity(op.Context(session), stderr)
		defer closeActivity()
		return p.reviewedMCP(parent, in, version, o)
	}
	if importing {
		return p.importProfiles(ctx, o, in, importOP)
	}
	if listOP {
		return p.listOP(ctx, f.Args()[2:])
	}
	if cmd == "batch" {
		if f.Arg(1) == "check" {
			return p.batchCheck(ctx, o, f.Arg(2))
		}
		if !f.Changed("limit") {
			o.limit = 0
		}
		return p.batchReport(ctx, o, f.Arg(2), preset)
	}
	if cmd == "workbook" {
		return p.workbook(ctx, o)
	}
	if cmd == "render" || cmd == "stats" && f.NArg() == 1 {
		if o.client != "" {
			if err := o.previewClientTheme(); err != nil {
				return fail(2, err)
			}
		}
		if o.chart.Kind == "" && !f.Changed("limit") && (machine || o.writesFiles() || o.interactive) {
			o.limit = 0
		}
		return p.offlineRows(ctx, cmd, o, in)
	}
	if cmd == "doctor" {
		return p.doctor(ctx, o)
	}
	if cmd == "activity" {
		return p.activity(ctx, in, o.inboxDir)
	}
	if cmd == "grants" {
		return p.grants(f, o)
	}
	if cmd == "clients" {
		if addingClient(f) {
			return p.addClient(f.Arg(2), o.clientProfiles)
		}
		return p.clients(f.Arg(1))
	}
	if cmd == "config" {
		path, err := config.Path()
		if err != nil {
			return fail(1, err)
		}
		if f.Arg(1) == "path" {
			if machine {
				return output(out, stderr, map[string]string{"path": path})
			}
			fmt.Fprintln(out, render.Cell(path))
			return 0
		}
		cfg, err := config.LoadFromPath(path)
		if err != nil {
			return fail(1, profileError(err))
		}
		if err = cfg.ValidatePreferences(); err != nil {
			return fail(2, err)
		}
		if err = clients.Check(cfg); err != nil {
			return fail(2, err)
		}
		if err = checkClientThemes(cfg); err != nil {
			return fail(2, err)
		}
		for _, profile := range cfg.Connections {
			if profile.HasSecretRef() && profile.Validate() != nil {
				return fail(2, errcode.InvalidProfile.New("invalid secret reference profile"))
			}
			if profile.SSH != nil && profile.Validate() != nil {
				return fail(2, errcode.InvalidProfile.New("invalid SSH database profile"))
			}
		}
		if machine {
			return output(out, stderr, map[string]bool{"valid": true})
		}
		fmt.Fprintln(out, "OK")
		return 0
	}
	if cmd == "diff" {
		if isQueryDiff(f) {
			sql, err := readSnapshotSQL("diff query", o.file, in)
			if err != nil {
				return fail(2, err)
			}
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, o.timeout)
			defer cancel()
			return p.diffQuery(ctx, o, sql)
		}
		if o.from != "" {
			return p.diffSchemas(ctx, o)
		}
		if !f.Changed("limit") && (machine || o.interactive) {
			o.limit = 0
		}
		return p.diffRows(ctx, o, f.Arg(1), f.Arg(2), in)
	}
	if cmd == "completion" {
		script, err := completion(f.Arg(1))
		if err != nil {
			return fail(2, err)
		}
		if _, err = io.WriteString(out, script); err != nil {
			return fail(1, err)
		}
		return 0
	}
	if cmd == "drivers" {
		return p.drivers()
	}
	var sql string
	var template *boundReport
	if cmd == "query" || cmd == "explain" || cmd == "sql" || cmd == "report" && !isReportPackage(f) || cmd == "stats" {
		if reportDiscovery(f) {
			if preset != nil {
				return p.describePreset(o.presetName, preset)
			}
			return p.discoverReports(f.Arg(1), f.Arg(2))
		}
		if cmd == "report" && o.compare.period == "" && o.chart.Kind == "" && !f.Changed("limit") {
			o.limit = 0
			if f.Arg(1) == "preview" {
				o.limit = defaultPreviewLimit
			}
		}
		if isIncremental(f) {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, o.timeout)
			defer cancel()
			return p.incrementalReport(ctx, o, f.Arg(2), preset)
		}
		if executesTemplate(f) {
			template, err = o.bindReport(f.Arg(2), preset)
		} else if cmd == "stats" {
			sql, err = readSQL(f.Arg(2), o.file, in)
		} else {
			sql, err = readSQL(f.Arg(1), o.file, in)
			if o.dryRun && err != nil {
				return fail(2, errors.New("provide nonempty SQL as one argument, a readable --file or stdin"))
			}
		}
		if err != nil {
			return fail(2, err)
		}
		if o.dryRun {
			return p.planReport(o, f, template)
		}
		if template != nil && o.outputDir != "" {
			if err := o.setReportPaths(template.Name); err != nil {
				return fail(1, err)
			}
		}
		if cmd == "sql" {
			if machine {
				return output(out, stderr, map[string]string{"sql": sql})
			}
			lines, _ := render.SQL(sql, width, p.colors, -1, 0)
			fmt.Fprintln(out, strings.Join(lines, "\n"))
			return 0
		}
	}

	var layout *dashboardLayout
	if isReportPackage(f) {
		layout, err = loadPackageLayout(o.file, o.params)
		if err != nil {
			return fail(2, err)
		}
		if o.dryRun {
			return p.planPackage(layout, o)
		}
	} else if cmd == "dashboard" {
		layout, err = loadDashboard(o.file, o.params)
		if err != nil {
			return fail(2, err)
		}
	}
	if o.discoveryPath != "" {
		discovery, err := mcpserver.LoadDiscovery(o.discoveryPath)
		if err != nil {
			return fail(2, err)
		}
		parent, closeActivity := o.startActivity(op.Context(session), stderr)
		defer closeActivity()
		if err := discovery.Serve(parent, version, o.timeout, in, out); err != nil && session.Err() == nil {
			return fail(1, err)
		}
		return 0
	}
	var policy *mcpserver.Policy
	failTarget := fail
	if contextSnapshot {
		failTarget = func(code int, err error) int {
			return fail(code, errcode.Redact(err, "cannot resolve or open the context database target"))
		}
	}
	if cmd == "watch" {
		sql, err = readSnapshotSQL("watch", o.file, in)
		if err != nil {
			return fail(2, err)
		}
		failTarget = func(code int, _ error) int {
			return fail(code, errors.New("cannot resolve watch database target"))
		}
	}
	if o.policyPath != "" || o.grant.id != "" {
		if o.grant.id != "" {
			policy, err = mcpserver.LoadGrant(session, o.grant.id)
		} else {
			policy, err = mcpserver.LoadPolicy(o.policyPath)
		}
		if err != nil {
			return fail(2, err)
		}
		o.name = policy.Profile()
		op.Target(o.name, false)
		if policy.HasTaskBudget() {
			parent, closeActivity := o.startActivity(op.Context(session), stderr)
			defer closeActivity()
			if err := mcpserver.Serve(parent, nil, version, o.timeout, in, out, policy); err != nil && session.Err() == nil {
				return fail(1, err)
			}
			return 0
		}
		failTarget = func(code int, err error) int {
			if expired := policy.CheckExpiry(); expired != nil {
				return fail(1, expired)
			}
			return fail(code, errcode.Redact(err, "cannot resolve MCP policy profile"))
		}
	}
	if template != nil || layout != nil || o.suggestions.review || o.suggestions.accept || o.contract != nil {
		failTarget = func(code int, err error) int {
			if ctx.Err() != nil {
				return fail(1, ctx.Err())
			}
			return fail(code, errcode.Redact(err, "cannot resolve or open the report database target"))
		}
	}
	cfg := &config.Config{ActiveConnIndex: -1}
	if cmd == "" || cmd == "connections" || o.name != "" {
		cfg, err = config.Load()
		if err != nil {
			return failTarget(1, profileError(err))
		}
	}
	if cmd == "connections" {
		return p.profiles(cfg, f.Args()[1:], o, in)
	}
	// Provider reads share the setup deadline, including MCP policy limits.
	// The TUI and watch create a fresh context per connection attempt.
	var cancel context.CancelFunc
	if cmd != "" && cmd != "watch" {
		ctx, cancel = policy.OperationContext(session, o.timeout)
		defer cancel()
	}
	var ssh *sshtunnel.Config
	switch {
	case o.name != "":
		// A policy can only bind its exact saved profile. Alias expansion
		// belongs exclusively to the user's --conn selector.
		find := cfg.Find
		if policy == nil {
			find = cfg.ResolveConnection
		}
		index, err := find(o.name)
		if err != nil {
			return failTarget(2, profileError(err))
		}
		cfg.ActiveConnIndex = index
		c := cfg.ActiveConnection()
		o.name = c.Name
		if o.receipts.deliveryID != "" && (!config.ValidPublicName(c.Name) || cfg.ValidateClients() != nil) {
			return fail(2, errors.New("--delivery-id requires a public profile name and valid client settings"))
		}
		op.Target(c.Name, false)
		if policy != nil {
			policy, err = policy.WithProfile(*c)
			if err != nil {
				return failTarget(2, err)
			}
			if err := policy.CheckExpiry(); err != nil {
				return fail(1, err)
			}
		}
		if template != nil {
			o.mask = o.mask.WithRequired(c.RequiredReportMasks(template.Name))
		}
		if cmd == "report" {
			o.reportTheme, err = o.profileTheme(cfg, c.Name)
			if err != nil {
				return fail(2, err)
			}
		}
		if layout != nil {
			for i := range layout.Sections {
				s := &layout.Sections[i]
				s.mask = s.mask.WithRequired(c.RequiredReportMasks(s.Report))
			}
		}
		ssh = c.SSH
		if cmd == "" {
			// Pass the selected profile to the TUI even when several names
			// resolve to the same DSN. Preserve the missing-env diagnostic.
			if !c.HasSecretRef() && c.Keyring == "" && ssh == nil && c.Env != "" && c.DSN() == "" {
				return failTarget(2, fmt.Errorf("set %s to use this connection", c.Env))
			}
			break
		}
		if cmd == "watch" && c.HasSecretRef() {
			if err := c.Validate(); err != nil {
				return failTarget(1, profileError(err))
			}
			o.watchProfile = c
			break
		}
		o.dsn, err = c.ResolveDSNContext(ctx)
		if err != nil {
			return failTarget(1, profileError(err))
		}
		if o.dsn == "" {
			return failTarget(2, profileError(fmt.Errorf("set %s to use this connection", c.Env)))
		}
	case o.demo:
		o.dsn = db.DemoDSN
	case o.sqlite != "":
		o.dsn = config.SQLiteDSN(o.sqlite)
	case o.dsn == "":
		o.dsn = os.Getenv("LAZYDB_DSN")
	}
	if cmd == "" {
		if err := cfg.ValidatePreferences(); err != nil {
			return fail(2, err)
		}
		var m tui.Model
		if o.name == "" && o.dsn == "" {
			m = tui.New(cfg)
		} else {
			m = tui.NewWithDSN(cfg, o.dsn)
		}
		if o.receipts.keep > 0 {
			m.KeepReceipts(o.receipts.keep)
		}
		final, err := tea.NewProgram(m, tea.WithContext(ctx), tea.WithFilter(tui.FilterEditorInterrupt)).Run()
		if model, ok := final.(tui.Model); ok {
			model.Close()
			if err == nil && model.SaveSession() != nil {
				return fail(1, errors.New("cannot save workspace session"))
			}
			if err == nil && model.SavePalette() != nil {
				return fail(1, errors.New("cannot save private palette preferences"))
			}
		}
		if err != nil && ctx.Err() == nil && !errors.Is(err, tea.ErrInterrupted) {
			return fail(1, err)
		}
		return 0
	}
	if o.dsn == "" && o.watchProfile == nil {
		return fail(2, errors.New("set LAZYDB_DSN or supply --conn, --dsn, --sqlite or --demo"))
	}
	if cmd == "explain" {
		if err := checkExplainTarget(o.dsn); err != nil {
			return fail(1, err)
		}
	}
	if cmd == "watch" {
		return p.watch(ctx, in, sql, o, ssh)
	}
	if err := policy.CheckExpiry(); err != nil {
		return fail(1, err)
	}
	pool, err := db.OpenWithSSH(ctx, o.dsn, true, ssh)
	if err != nil {
		err = databaseError(ctx, err, errcode.ConnectionFailed)
		if o.page {
			return fail(1, errcode.Redact(err, "cannot open query database target"))
		}
		if cmd == "mcp" {
			if expired := policy.CheckExpiry(); expired != nil {
				return fail(1, expired)
			}
			return fail(1, errcode.Redact(err, "cannot open MCP database target"))
		}
		if c := cfg.ActiveConnection(); o.name != "" && (c.HasSecretRef() || c.Keyring != "") && ssh == nil {
			return fail(1, errcode.Redact(err, "cannot open saved database connection"))
		}
		return failTarget(1, err)
	}
	defer pool.Close()
	if ssh != nil || o.grant.id != "" {
		// Interrupt blocked driver I/O even when a remote peer has stopped
		// responding. MCP cancels its setup context before serving requests.
		lifetime := ctx
		if cmd == "mcp" {
			lifetime = policy.Lifetime(session)
		}
		stop := context.AfterFunc(lifetime, pool.Close)
		defer stop()
	}
	if layout != nil {
		if isReportPackage(f) {
			return p.reportPackage(ctx, pool, layout, o)
		}
		if err := p.dashboard(ctx, pool, layout, o.htmlPath); err != nil {
			return fail(1, err)
		}
		return 0
	}
	if cmd == "stats" {
		return p.stats(ctx, o, func(consume func(*db.QueryResult) error) (bool, error) {
			return db.StreamRead(ctx, pool, sql, o.limit, consume)
		})
	}
	if cmd == "report" {
		if isReportCompare(f) {
			return p.compareReport(ctx, pool, template, o, cfg.ActiveConnection())
		}
		if isReportDeliver(f) {
			return p.deliverReport(ctx, pool, template, o, cfg, in)
		}
		var reportArgs []any
		if template != nil {
			sql, reportArgs = template.SQL(pool.Driver()), template.args
			o.bindReceiptSource(template, cfg, pool)
		}
		if o.suggestions.review {
			return p.reportMaskReview(ctx, pool, sql, o.mask, reportArgs...)
		}
		if f.Arg(1) == "preview" {
			return p.previewReport(ctx, pool, template, o)
		}
		if err := p.reportFiles(ctx, pool, sql, o, reportArgs...); err != nil {
			if template != nil || o.suggestions.accept || o.contract != nil {
				err = templateRunError(ctx, err)
			}
			return fail(1, databaseError(ctx, err, errcode.Failed))
		}
		return 0
	}
	if cmd == "mcp" {
		cancel()
		policy, err = policy.WithContextTarget(pool, cfg.ActiveConnection(), o.dsn)
		if err != nil {
			return fail(1, err)
		}
		parent, closeActivity := o.startActivity(op.Context(session), stderr)
		defer closeActivity()
		if err := mcpserver.Serve(parent, pool, version, o.timeout, in, out, policy); err != nil && session.Err() == nil {
			return fail(1, err)
		}
		return 0
	}
	if contextSnapshot {
		if err := p.incrementalContext(ctx, pool, f.Arg(1), o, ssh); err != nil {
			return fail(1, databaseError(ctx, err, errcode.Failed))
		}
		return 0
	}
	if o.page {
		if err := p.queryPage(ctx, pool, sql, o, ssh); err != nil {
			return fail(1, err)
		}
		return 0
	}
	if err := p.database(ctx, pool, cmd, f.Args()[1:], sql, o); err != nil {
		return fail(1, databaseError(ctx, err, errcode.Failed))
	}
	return 0
}

func readSQL(arg, path string, in io.Reader) (string, error) {
	if path != "" && path != "-" {
		b, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		arg = string(b)
	} else if arg == "" && (path == "-" || !isTerminal(in)) {
		b, err := io.ReadAll(in)
		if err != nil {
			return "", err
		}
		arg = string(b)
	}
	if strings.TrimSpace(arg) == "" {
		return "", errors.New("provide SQL as one argument, --file or stdin")
	}
	return strings.TrimSuffix(arg, "\n"), nil
}

func report(stderr io.Writer, machine bool, code int, err error) int {
	return reportFor(stderr, machine, code, err, errcode.Other)
}

func reportFor(stderr io.Writer, machine bool, code int, err error, op errcode.Operation) int {
	violation, failedContract := errors.AsType[*contract.Violation](err)
	if failedContract {
		// A joined cleanup failure might include a private output path.
		err = errcode.InvalidInput.Wrap(violation)
	}
	if !machine {
		fmt.Fprintln(stderr, "lazydb:", render.Cell(err.Error()))
		return code
	}
	fallback := errcode.Failed
	if code == 2 {
		fallback = errcode.InvalidInput
	}
	message := err.Error()
	details := errcode.Classify(err, fallback).Fields()
	if failedContract {
		details["contract"] = violation
	}
	if rule, ok := errors.AsType[export.QualityViolation](err); ok {
		details["quality_rule"] = rule
	}
	var pg *pgconn.PgError
	if d, ok := errors.AsType[errcode.Diagnostic](err); ok {
		message, details = d.Message, d.Fields()
		if d.SQLState != "" {
			details["sqlstate"] = d.SQLState
		}
	} else if errors.As(err, &pg) {
		message = pg.Message
		details["sqlstate"] = pg.Code
		if pg.Position > 0 {
			details["position"] = pg.Position
		}
		if pg.Hint != "" {
			details["hint"] = pg.Hint
		}
	}
	details["message"] = message
	op.AddRecovery(details)
	_ = json.NewEncoder(stderr).Encode(map[string]any{"error": details})
	return code
}

func output(out, stderr io.Writer, v any) int {
	if err := json.NewEncoder(out).Encode(v); err != nil {
		return report(stderr, true, 1, err)
	}
	return 0
}
