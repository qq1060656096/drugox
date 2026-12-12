-- 各数据库写法相同，用通用文件
ALTER TABLE users ADD email VARCHAR(255);
CREATE INDEX idx_users_email ON users (email);
