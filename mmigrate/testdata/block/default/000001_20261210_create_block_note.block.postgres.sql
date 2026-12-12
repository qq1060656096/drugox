-- 函数体本身带分号，整块作为一条语句
-- +mmigrate StatementBegin
CREATE FUNCTION block_note() RETURNS text AS $$
BEGIN
  RETURN 'set;by;block';
END;
$$ LANGUAGE plpgsql;
-- +mmigrate StatementEnd
