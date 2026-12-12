CREATE TABLE block_items (id INT NOT NULL PRIMARY KEY, note VARCHAR(32));

-- 触发器本身带分号，整块作为一条语句
-- +mmigrate StatementBegin
CREATE TRIGGER block_items_note BEFORE INSERT ON block_items
FOR EACH ROW
BEGIN
  SET NEW.note = 'set;by;block';
END;
-- +mmigrate StatementEnd
