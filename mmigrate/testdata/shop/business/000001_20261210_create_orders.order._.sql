CREATE TABLE orders (
  id INTEGER NOT NULL PRIMARY KEY,
  status VARCHAR(16) NOT NULL
);
CREATE INDEX idx_orders_status ON orders (status);
