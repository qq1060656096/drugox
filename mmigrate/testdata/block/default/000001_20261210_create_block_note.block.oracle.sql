-- PL/SQL 块本身带分号，整块作为一条语句
-- +mmigrate StatementBegin
CREATE OR REPLACE FUNCTION block_note RETURN VARCHAR2 IS
BEGIN
  RETURN 'set;by;block';
END;
-- +mmigrate StatementEnd
