CREATE TABLE orders (id integer PRIMARY KEY);
CREATE TABLE items (
    id integer PRIMARY KEY,
    order_id integer NOT NULL,
    FOREIGN KEY (order_id) REFERENCES orders(id)
);
