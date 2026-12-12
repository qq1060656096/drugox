-- 开发环境的两个示例租户库，和 config/config.yaml 里 database.business.cluster_1 的 db_names 对应。
-- docker compose 的 mysql 容器第一次启动（数据卷为空）时执行一次，之后不再执行。
-- 新增租户：在 MySQL 里 CREATE DATABASE tenant_<租户 ID>，写进 db_names，再 make migrate 建表。
CREATE DATABASE IF NOT EXISTS tenant_1 CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci;
CREATE DATABASE IF NOT EXISTS tenant_2 CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci;
