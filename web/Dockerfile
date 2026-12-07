FROM --platform=$BUILDPLATFORM node:22-alpine AS build
WORKDIR /app
RUN corepack enable
COPY package.json pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY . .
# 前端版本（spec 0008），由 CI 传入 sha-xxx，显示在控制台侧栏
ARG VERSION=dev
ENV VITE_APP_VERSION=$VERSION
RUN pnpm build

FROM nginx:1.27-alpine
# BACKEND_HOST: 控制面地址，如 stander-controller:8123
ENV BACKEND_HOST=127.0.0.1:8123
COPY deploy/nginx.conf /etc/nginx/templates/default.conf.template
COPY --from=build /app/dist /usr/share/nginx/html
