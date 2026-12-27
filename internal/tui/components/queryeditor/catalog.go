package queryeditor

// ChangesCatalog recognizes DDL and session changes in editor statements,
// skipping comments and quoted text using the editor's dialect-aware lexer.
// It is only a refresh hint, never an authorization or execution check.
func ChangesCatalog(sql, driver string) bool {
	var verb string
	for sql != "" {
		n, token, err := statementToken(sql, driver)
		if err != nil {
			return true
		}
		switch token {
		case "CREATE", "ALTER", "DROP", "RENAME", "TRUNCATE", "ATTACH", "DETACH",
			"GRANT", "REVOKE", "DENY", "USE", "RESET", "DISCARD", "REINDEX",
			"EXEC", "EXECUTE", "CALL", "ROLLBACK":
			return true
		case "SET", "DO":
			if verb == "" {
				return true
			}
		case "INTO":
			if verb == "SELECT" {
				return true
			}
		}
		if sql[0] == ';' {
			verb = ""
		} else if verb == "" {
			verb = token
		}
		sql = sql[n:]
	}
	return false
}
