CREATE TABLE broken_partial (id INTEGER NOT NULL PRIMARY KEY);
-- 故意写错：少了右括号，四种数据库都会报错
CREATE TABLE broken_bad (id INTEGER NOT NULL PRIMARY KEY;
