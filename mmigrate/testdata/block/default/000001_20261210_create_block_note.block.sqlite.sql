CREATE TABLE block_items (id INTEGER NOT NULL PRIMARY KEY, note VARCHAR(32));

-- 触发器本身带分号，整块作为一条语句
-- +mmigrate StatementBegin
CREATE TRIGGER block_items_note AFTER INSERT ON block_items
BEGIN
  UPDATE block_items SET note = 'set;by;block' WHERE id = NEW.id;
END;
-- +mmigrate StatementEnd
