FROM --platform=$BUILDPLATFORM golang:1.24-alpine AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
ENV GOTOOLCHAIN=local
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/naive-admin .

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata
ENV TZ=Asia/Shanghai APP_PORT=8085
WORKDIR /app
COPY --from=build /out/naive-admin /app/naive-admin
# 程序启动时必须能读到 .env；放一个空文件，真实配置（Mysql、JWT_SIGNING_KEY、STANDER_URL 等）通过环境变量注入
RUN touch /app/.env
EXPOSE 8085
ENTRYPOINT ["/app/naive-admin"]
