# dev：开发环境。源码挂载到 /src，air 监听文件变化后重新编译、重启
FROM golang:1.27 AS dev
RUN go install github.com/air-verse/air@v1.67.5
WORKDIR /src
EXPOSE 8080
CMD ["air", "-c", ".air.toml"]

# build：开 cgo 编译（队列的 SQLite 驱动要 cgo），动态链接 glibc。
# 固定用 Debian 13（trixie）的镜像，和最终镜像的 Debian 版本一致，否则运行时可能报 GLIBC_x.xx not found
FROM golang:1.27-trixie AS build
WORKDIR /src
# 先只复制 go.mod、go.sum 下载依赖，依赖不变时可以复用这一层缓存
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o /out/app ./cmd/app
# 项目级翻译目录 translations/ 是可选的，没有时建一个空的，最终阶段的 COPY 才不会失败；
# runtime/ 是运行时写文件（如文件日志）的目录，最终阶段改成 nonroot 用户可写
RUN mkdir -p translations /out/runtime

# 最终镜像：只有可执行文件和运行需要的文件，以非 root 用户运行。
# 配置文件、翻译目录都按当前目录查找，所以工作目录是 /app
# 用带 glibc 的 distroless/base，Debian 版本和 build 阶段一致
FROM gcr.io/distroless/base-debian13:nonroot
WORKDIR /app
COPY --from=build /out/app /app/app
COPY --from=build /src/config /app/config
COPY --from=build /src/translations /app/translations
COPY --from=build --chown=65532:65532 /out/runtime /app/runtime
EXPOSE 8080
ENTRYPOINT ["/app/app"]
CMD ["serve"]
