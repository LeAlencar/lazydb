package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
)

// DemoDSN is intentionally independent of local profiles and environment variables.
const DemoDSN = "demo:"

const DemoQuery = `SELECT city, COUNT(*) AS orders, SUM(total) AS revenue
FROM orders JOIN customers USING (customer_id)
GROUP BY city ORDER BY revenue DESC;`

func openDemo(ctx context.Context) (Backend, error) {
	// Get the registered SQLite driver (including its SQL functions) without
	// opening a physical connection. Only the connector below opens one.
	registered, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	pool := sql.OpenDB(demoConnector{registered.Driver()})
	registered.Close()
	pool.SetMaxOpenConns(1)
	if err := pool.PingContext(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &sqliteBackend{db: pool, path: "demo", readOnly: true}, nil
}

// An interrupt can make database/sql discard a connection. Both the in-memory
// database and query_only belong to that connection, so seed every replacement.
type demoConnector struct{ sqlite driver.Driver }

func (c demoConnector) Driver() driver.Driver { return c.sqlite }

func (c demoConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.sqlite.Open(":memory:")
	if err != nil {
		return nil, err
	}
	exec, ok := conn.(driver.ExecerContext)
	if !ok {
		conn.Close()
		return nil, errors.New("SQLite driver cannot initialize the demo")
	}
	_, err = exec.ExecContext(ctx, `
		CREATE TABLE customers (customer_id INTEGER PRIMARY KEY, name TEXT NOT NULL, city TEXT NOT NULL);
		CREATE TABLE orders (id INTEGER PRIMARY KEY, customer_id INTEGER NOT NULL REFERENCES customers, total NUMERIC, status TEXT);
		CREATE INDEX orders_customer ON orders(customer_id);
		INSERT INTO customers VALUES (1,'Marina','São Paulo'),(2,'João','Belém'),(3,'Akira','Tokyo'),(4,'Iara','Recife'),(5,'Alice','Porto');
		INSERT INTO orders VALUES (101,1,92.75,'paid'),(102,2,154.25,'paid'),(103,3,53.75,'shipped'),
			(104,4,86.25,'paid'),(105,5,41.75,'pending'),(106,1,118.5,'paid'),(107,2,18.5,'shipped');
		CREATE VIEW pending_orders AS SELECT * FROM orders WHERE status='pending';
		PRAGMA query_only=ON;`, nil)
	if err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}
