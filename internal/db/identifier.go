package db

import mssql "github.com/microsoft/go-mssqldb"

// QuoteIdentifier quotes a single catalog name. Quote each part of a qualified
// identifier separately, since dots may also be part of a name.
func QuoteIdentifier(driver, name string) string {
	switch driver {
	case "clickhouse":
		return clickHouseQuote(name)
	case "mysql", "mariadb":
		return mysqlQuote(name)
	case "sqlserver":
		return mssql.TSQLQuoter{}.ID(name)
	case "oracle":
		return oracleQuote(name)
	default:
		return sqliteIdent(name) // SQLite and PostgreSQL use standard double quotes.
	}
}
