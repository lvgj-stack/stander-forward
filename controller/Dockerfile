# stander 控制面镜像（同一个二进制也可用 -a/-k 参数作为 agent 运行）
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS TARGETARCH
ARG VERSION=dev
WORKDIR /src
ENV GOTOOLCHAIN=local
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/stander .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/nginx-check ./cmd/nginx-check

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata
ENV TZ=Asia/Shanghai
COPY --from=build /out/stander /usr/local/bin/stander
COPY --from=build /out/nginx-check /usr/local/bin/nginx-check
EXPOSE 8123
ENTRYPOINT ["stander"]
# 控制面配置（含数据库密码）在运行时挂载，不打进镜像
CMD ["-c", "/etc/stander/stander.yaml"]
