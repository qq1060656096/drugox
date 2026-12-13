# drugox-hello

简体中文 | [English](README.en.md)

基于 [drugox](https://github.com/qq1060656096/drugox) 的 Go 应用：HTTP、配置、日志、多语言。开发约定见 [AGENTS.md](AGENTS.md)。

## 运行

需要 Go 1.27 及以上。

```bash
cp .env.example .env   # 本地环境变量，按需修改
make run               # 热重载运行，第一次会把 air 安装到 ./bin
```

修改 `.go`、`.yaml`、`.toml` 文件后会自动重新编译、重启。不想用热重载时直接运行：

```bash
go run ./cmd/app serve
```

试一下（默认语言是中文，`Accept-Language` 或 `?lang=en` 可以切换语言）：

```bash
curl http://localhost:8080/healthz
curl 'http://localhost:8080/hello?name=Gopher'                           # {"message":"你好，Gopher！"}
curl -H 'Accept-Language: en' 'http://localhost:8080/hello?name=Gopher'  # {"message":"Hi, Gopher!"}
```

## 测试

```bash
make test    # 单元测试
make check   # 提交前检查：格式 + vet + lint + 单元测试
```

## 构建

编译成可执行文件，在项目根目录运行（配置文件按当前目录查找）：

```bash
make build
./bin/drugox-hello serve
```

构建生产镜像并运行（镜像里只有可执行文件、`config/` 和项目级 `translations/`，以非 root 用户运行）：

```bash
make docker-build
docker run --rm -p 8080:8080 -e APP_ENV=prod drugox-hello
```

镜像里没有 `.env`，配置里引用的环境变量用 `docker run -e` 或编排工具传入。
