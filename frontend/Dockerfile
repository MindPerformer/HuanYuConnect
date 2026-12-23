# syntax=docker/dockerfile:1
# docker buildx build --build-context webconfig=./deploy ./frontend
FROM --platform=$BUILDPLATFORM node:24-bookworm-slim AS build
WORKDIR /src
COPY package.json package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci
COPY . .
RUN npm run build

FROM nginx:stable-alpine
COPY --from=build /src/dist/ /usr/share/nginx/html/
COPY --from=webconfig /nginx.conf /etc/nginx/templates/default.conf.template
ENV HYC_EDGE_PROXY_CIDR=127.0.0.1 NGINX_ENVSUBST_FILTER=^HYC_EDGE_PROXY_CIDR$
EXPOSE 80
HEALTHCHECK --interval=10s --timeout=4s --start-period=5s --retries=3 \
    CMD wget -q -T 3 -O /dev/null http://127.0.0.1/ || exit 1
