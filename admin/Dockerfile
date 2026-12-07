# 构建上下文为仓库根目录：docker build -f admin/Dockerfile .
# admin 通过 go.mod replace 直接引用本仓库的 controller 代码
FROM --platform=$BUILDPLATFORM golang:1.24-alpine AS build
ARG TARGETOS TARGETARCH
WORKDIR /src/admin
ENV GOTOOLCHAIN=local
COPY controller/go.mod controller/go.sum /src/controller/
COPY admin/go.mod admin/go.sum ./
RUN go mod download
COPY controller /src/controller
COPY admin .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/naive-admin .

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata
ENV TZ=Asia/Shanghai APP_PORT=8085
WORKDIR /app
COPY --from=build /out/naive-admin /app/naive-admin
# 配置（Mysql、JWT_SIGNING_KEY、STANDER_URL 等）通过环境变量注入；.env 可选
EXPOSE 8085
ENTRYPOINT ["/app/naive-admin"]
