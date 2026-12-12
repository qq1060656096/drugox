-- 函数体本身带分号，整块作为一条语句
-- +mmigrate StatementBegin
CREATE FUNCTION dbo.block_note() RETURNS VARCHAR(32)
AS
BEGIN
  RETURN 'set;by;block';
END;
-- +mmigrate StatementEnd
