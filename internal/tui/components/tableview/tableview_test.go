package tableview

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
)

func keyPress(r rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: r, Text: string(r)}
}

func sampleResult() *db.QueryResult {
	return &db.QueryResult{
		Columns: []string{"id", "name", "email"},
		Rows: [][]string{
			{"1", "Alice", "alice@example.com"},
			{"2", "Bob", "bob@example.com"},
			{"3", "Charlie", "charlie@example.com"},
		},
	}
}

func sampleColumns() []db.ColumnInfo {
	return []db.ColumnInfo{
		{Name: "id", DataType: "integer", IsNullable: false, Default: "", IsPrimary: true},
		{Name: "name", DataType: "text", IsNullable: false, Default: "", IsPrimary: false},
		{Name: "email", DataType: "text", IsNullable: true, Default: "", IsPrimary: false},
	}
}

func sampleIndexes() []db.IndexInfo {
	return []db.IndexInfo{
		{Name: "users_pkey", Columns: []string{"id"}, IsUnique: true},
		{Name: "users_email_idx", Columns: []string{"email"}, IsUnique: false},
	}
}

func setupModel() Model {
	m := New()
	m.SetSize(120, 30)
	m.schema = "public"
	m.tableName = "users"
	return m
}

func TestNew(t *testing.T) {
	m := New()
	if m.activeTab != TabData {
		t.Errorf("expected activeTab=TabData, got %d", m.activeTab)
	}
	if m.loading {
		t.Error("expected loading=false")
	}
	if m.currentPage != 0 {
		t.Error("expected currentPage=0")
	}
	if m.totalRows != 0 {
		t.Error("expected totalRows=0")
	}
}

func TestTotalPages(t *testing.T) {
	tests := []struct {
		name      string
		totalRows int
		wantPages int
	}{
		{"zero rows", 0, 1},
		{"one row", 1, 1},
		{"exact page", PageSize, 1},
		{"one over", PageSize + 1, 2},
		{"two pages exact", PageSize * 2, 2},
		{"large", PageSize*5 + 50, 6},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := New()
			m.totalRows = tt.totalRows
			got := m.TotalPages()
			if got != tt.wantPages {
				t.Errorf("TotalPages()=%d, want %d", got, tt.wantPages)
			}
		})
	}
}

func TestSetLoading(t *testing.T) {
	m := New()
	m.err = "old error"
	m.copyMsg = "Copied!"
	m.SetLoading("public", "users")

	if !m.loading {
		t.Error("expected loading=true")
	}
	if m.schema != "public" {
		t.Errorf("expected schema=public, got %s", m.schema)
	}
	if m.tableName != "users" {
		t.Errorf("expected tableName=users, got %s", m.tableName)
	}
	if m.err != "" {
		t.Error("expected err to be cleared")
	}
	if m.copyMsg != "" {
		t.Error("expected copyMsg to be cleared")
	}
}

func TestSetData(t *testing.T) {
	m := setupModel()
	m.loading = true
	m.SetData(sampleResult())

	if m.loading {
		t.Error("expected loading=false after SetData")
	}
}

func TestSetDataNil(t *testing.T) {
	m := setupModel()
	m.SetData(nil)
	if m.loading {
		t.Error("expected loading=false after SetData(nil)")
	}
}

func TestSetDataEmptyColumns(t *testing.T) {
	m := setupModel()
	m.SetData(&db.QueryResult{Columns: []string{}, Rows: [][]string{}})
	if m.loading {
		t.Error("expected loading=false")
	}
}

func TestSetError(t *testing.T) {
	m := New()
	m.loading = true
	m.SetError("connection refused")

	if m.loading {
		t.Error("expected loading=false after SetError")
	}
	if m.err != "connection refused" {
		t.Errorf("expected err='connection refused', got '%s'", m.err)
	}
}

func TestSetTotalRowsAndPage(t *testing.T) {
	m := New()
	m.SetTotalRows(500)
	m.SetPage(2)

	if m.totalRows != 500 {
		t.Errorf("expected totalRows=500, got %d", m.totalRows)
	}
	if m.currentPage != 2 {
		t.Errorf("expected currentPage=2, got %d", m.currentPage)
	}
}

func TestAccessors(t *testing.T) {
	m := New()
	m.schema = "myschema"
	m.tableName = "mytable"
	m.currentPage = 3

	if m.Schema() != "myschema" {
		t.Errorf("Schema()=%s, want myschema", m.Schema())
	}
	if m.TableName() != "mytable" {
		t.Errorf("TableName()=%s, want mytable", m.TableName())
	}
	if m.CurrentPage() != 3 {
		t.Errorf("CurrentPage()=%d, want 3", m.CurrentPage())
	}
}

func TestTabSwitching(t *testing.T) {
	tests := []struct {
		key     string
		wantTab int
	}{
		{"1", TabData},
		{"2", TabStructure},
		{"3", TabIndexes},
		{"1", TabData},
	}

	m := setupModel()
	for _, tt := range tests {
		var cmd tea.Cmd
		m, cmd = m.Update(keyPress(rune(tt.key[0])))
		if cmd != nil {
			t.Errorf("key %s: expected nil cmd", tt.key)
		}
		if m.activeTab != tt.wantTab {
			t.Errorf("key %s: activeTab=%d, want %d", tt.key, m.activeTab, tt.wantTab)
		}
	}
}

func TestNextPageEmitsMessage(t *testing.T) {
	m := setupModel()
	m.totalRows = 500
	m.currentPage = 0

	m, cmd := m.Update(keyPress('n'))
	if cmd == nil {
		t.Fatal("expected cmd from 'n' key")
	}
	msg := cmd()
	reqPage, ok := msg.(RequestPageMsg)
	if !ok {
		t.Fatalf("expected RequestPageMsg, got %T", msg)
	}
	if reqPage.Page != 1 {
		t.Errorf("expected Page=1, got %d", reqPage.Page)
	}
	if reqPage.Schema != "public" || reqPage.Table != "users" {
		t.Errorf("unexpected schema/table: %s.%s", reqPage.Schema, reqPage.Table)
	}
}

func TestNextPageAtLastPage(t *testing.T) {
	m := setupModel()
	m.totalRows = 200
	m.currentPage = 0 // only 1 page

	m, cmd := m.Update(keyPress('n'))
	if cmd != nil {
		t.Error("expected nil cmd when already on last page")
	}
}

func TestPrevPageEmitsMessage(t *testing.T) {
	m := setupModel()
	m.totalRows = 500
	m.currentPage = 2

	m, cmd := m.Update(keyPress('p'))
	if cmd == nil {
		t.Fatal("expected cmd from 'p' key")
	}
	msg := cmd()
	reqPage, ok := msg.(RequestPageMsg)
	if !ok {
		t.Fatalf("expected RequestPageMsg, got %T", msg)
	}
	if reqPage.Page != 1 {
		t.Errorf("expected Page=1, got %d", reqPage.Page)
	}
}

func TestPrevPageAtFirstPage(t *testing.T) {
	m := setupModel()
	m.currentPage = 0

	m, cmd := m.Update(keyPress('p'))
	if cmd != nil {
		t.Error("expected nil cmd when already on first page")
	}
}

func TestRefreshEmitsMessage(t *testing.T) {
	m := setupModel()

	m, cmd := m.Update(keyPress('r'))
	if cmd == nil {
		t.Fatal("expected cmd from 'r' key")
	}
	msg := cmd()
	ref, ok := msg.(RefreshMsg)
	if !ok {
		t.Fatalf("expected RefreshMsg, got %T", msg)
	}
	if ref.Schema != "public" || ref.Table != "users" {
		t.Errorf("unexpected schema/table: %s.%s", ref.Schema, ref.Table)
	}
}

func TestRefreshNoTable(t *testing.T) {
	m := New()
	m.SetSize(120, 30)

	_, cmd := m.Update(keyPress('r'))
	if cmd != nil {
		t.Error("expected nil cmd when no table selected")
	}
}

func TestNextPageNoTable(t *testing.T) {
	m := New()
	m.SetSize(120, 30)

	_, cmd := m.Update(keyPress('n'))
	if cmd != nil {
		t.Error("expected nil cmd when no table selected")
	}
}

func TestCopiedMsgUpdatesCopyMsg(t *testing.T) {
	m := setupModel()
	m, _ = m.Update(CopiedMsg{Value: "hello"})
	if m.copyMsg != "Copied!" {
		t.Errorf("expected copyMsg='Copied!', got '%s'", m.copyMsg)
	}
}

func TestCopyErrMsgUpdatesCopyMsg(t *testing.T) {
	m := setupModel()
	m, _ = m.Update(CopyErrMsg{Err: nil})
	if m.copyMsg != "Copy failed" {
		t.Errorf("expected copyMsg='Copy failed', got '%s'", m.copyMsg)
	}
}

func TestDelayedTableView(t *testing.T) {
	m := setupModel()
	m.SetData(sampleResult())
	m.SetLoading("public", "users")
	if view := ansi.Strip(m.View()); !strings.Contains(view, "Alice") || strings.Contains(view, "Loading") {
		t.Fatalf("quick refresh flashed a loading frame:\n%s", view)
	}
	m.ShowSkeleton(nil)
	view := ansi.Strip(m.View())
	if !strings.Contains(view, "Loading") || !strings.Contains(view, "email") || strings.Contains(view, "Alice") {
		t.Fatalf("expected headings without stale values:\n%s", view)
	}
	m.SetLoading("other", "users")
	if strings.Contains(ansi.Strip(m.View()), "email") {
		t.Fatal("old page leaked across schemas")
	}
	m.ShowSkeleton([]db.ColumnInfo{{Name: "東京\ncity"}})
	if view := ansi.Strip(m.View()); !strings.Contains(view, "東京↵city") || strings.Contains(view, "email") {
		t.Fatalf("missing catalog heading or stale grid:\n%s", view)
	}
	m.SetData(sampleResult())
	m.ShowSkeleton(nil)
	if m.skeleton != nil || !m.DataActive() || !strings.Contains(ansi.Strip(m.View()), "Alice") {
		t.Fatal("late skeleton covered a completed page")
	}
}

func TestViewShowsError(t *testing.T) {
	m := setupModel()
	m.err = "connection refused"

	view := m.View()
	if !strings.Contains(view, "Error: connection refused") {
		t.Error("expected view to contain error message")
	}
}

func TestViewShowsTableName(t *testing.T) {
	m := setupModel()
	m.SetData(sampleResult())

	view := m.View()
	if !strings.Contains(view, "public.users") {
		t.Error("expected view to contain 'public.users'")
	}
}

func TestViewShowsPaginationFooter(t *testing.T) {
	m := setupModel()
	m.SetData(sampleResult())
	m.SetTotalRows(500)
	m.SetPage(0)

	view := m.View()
	if !strings.Contains(view, "Showing 1") {
		t.Error("expected view to contain pagination info")
	}
	if !strings.Contains(view, "of 500 rows") {
		t.Error("expected view to contain total row count")
	}
}

func TestViewNoPaginationWhenNoTotalRows(t *testing.T) {
	m := setupModel()
	m.SetData(sampleResult())
	m.SetTotalRows(0)

	view := m.View()
	if strings.Contains(view, "Showing") {
		t.Error("expected no pagination footer when totalRows=0")
	}
}

func TestViewShowsCopyMsg(t *testing.T) {
	m := setupModel()
	m.SetData(sampleResult())
	m.copyMsg = "Copied!"

	view := m.View()
	if !strings.Contains(view, "Copied!") {
		t.Error("expected view to contain 'Copied!'")
	}
}

func TestViewTabLabels(t *testing.T) {
	m := setupModel()
	m.SetData(sampleResult())

	view := m.View()
	if !strings.Contains(view, "1 Data") {
		t.Error("expected view to contain '1 Data'")
	}
	if !strings.Contains(view, "2 Columns") {
		t.Error("expected view to contain '2 Columns'")
	}
	if !strings.Contains(view, "3 Indexes") {
		t.Error("expected view to contain '3 Indexes'")
	}
}

func TestViewNoPaginationOnStructureTab(t *testing.T) {
	m := setupModel()
	m.SetData(sampleResult())
	m.SetStructure(sampleColumns())
	m.SetTotalRows(500)
	m.activeTab = TabStructure

	view := m.View()
	if strings.Contains(view, "Showing") {
		t.Error("pagination footer should not appear on Structure tab")
	}
}

func TestSetFocused(t *testing.T) {
	m := New()
	m.SetFocused(true)
	if !m.focused {
		t.Error("expected focused=true")
	}
	m.SetFocused(false)
	if m.focused {
		t.Error("expected focused=false")
	}
}

func TestViewFocusedBorder(t *testing.T) {
	m := setupModel()
	m.SetData(sampleResult())

	m.SetFocused(false)
	unfocused := m.View()

	m.SetFocused(true)
	focused := m.View()

	// They should differ (border color changes)
	if unfocused == focused {
		t.Error("expected different views for focused vs unfocused")
	}
}

func TestSetStructure(t *testing.T) {
	m := setupModel()
	m.activeTab = TabStructure
	m.SetStructure(sampleColumns())
	// Verify it doesn't panic and renders
	view := m.View()
	if !strings.Contains(view, "Column") {
		t.Error("expected Structure tab to show column headers")
	}
}

func TestSetIndexes(t *testing.T) {
	m := setupModel()
	m.activeTab = TabIndexes
	m.SetIndexes(sampleIndexes())
	view := m.View()
	if !strings.Contains(view, "Index Name") {
		t.Error("expected Indexes tab to show index headers")
	}
}

func TestPaginationSecondPage(t *testing.T) {
	m := setupModel()
	m.SetData(sampleResult())
	m.SetTotalRows(500)
	m.SetPage(1)

	view := m.View()
	if !strings.Contains(view, "Showing 201") {
		t.Errorf("expected page 2 to show 'Showing 201', got view:\n%s", view)
	}
}

func TestLinkKeepsOriginalIdentifiers(t *testing.T) {
	m := setupModel()
	target := FollowMsg{"sales.archive", "customer\naccounts"}
	m.SetForeignKeys([]db.ForeignKey{{Name: "fk\x1b[0m", Schema: target.Schema, Table: target.Table, Columns: []string{"one", "two"}, References: []string{"a", "b"}}}, nil)
	m, _ = m.Update(keyPress('4'))
	if view := m.View(); !strings.Contains(view, "two → b") || !strings.Contains(view, "customer↵accounts") {
		t.Fatal(view)
	}
	m, _ = m.Update(keyPress('j'))
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil || cmd() != target {
		t.Fatal("followed a formatted label")
	}
	m.SetForeignKeys(nil, nil)
	_, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil {
		t.Fatal("stale link")
	}
}

func TestInspectorFollowsCompositeKeyAndNulls(t *testing.T) {
	m := New()
	m.SetSize(60, 10)
	m.SetLoading("sales", "orders")
	m.SetData(&db.QueryResult{Columns: []string{"id", "customer", "site"}, Rows: [][]string{{"1", "a\nb", "3"}, {"2", "0", "4"}}, Nulls: [][]bool{nil, {false, true, false}}})
	m.SetForeignKeys([]db.ForeignKey{
		{Name: "order", Columns: []string{"id"}, Schema: "sales", Table: "receipt", References: []string{"order"}},
		{Name: "customer", Columns: []string{"site", "customer"}, Schema: "app", Table: "clients", References: []string{"site_id", "id"}},
	}, nil)
	m.grids[TabData].Key("right", 59, 8)
	key, values := m.Relation()
	if key.Name != "customer" || len(values) != 2 || values[0] != "3" || values[1] != "a\nb" {
		t.Fatal(key, values)
	}
	if s := ansi.Strip(m.Inspector(24, 15)); !strings.Contains(s, "app.clients") || !strings.Contains(s, "a↵b") {
		t.Fatal(s)
	}
	m.grids[TabData].Key("down", 59, 8)
	if _, values := m.Relation(); values != nil {
		t.Fatal("NULL key should not trigger a lookup")
	}
}

func TestPinAcrossPages(t *testing.T) {
	m := New()
	m.SetSize(80, 24)
	m.SetLoading("sales", "orders")
	m.SetData(sampleResult())
	m, _ = m.Update(keyPress('P'))
	m.SetLoading("sales", "orders")
	m.SetData(sampleResult())
	if !strings.Contains(ansi.Strip(m.View()), "◆ id") {
		t.Fatal("pin did not survive page change")
	}
	m.SetLoading("sales", "clients")
	m.SetData(sampleResult())
	if strings.Contains(ansi.Strip(m.View()), "◆ id") {
		t.Fatal("pin leaked to another table")
	}
}
