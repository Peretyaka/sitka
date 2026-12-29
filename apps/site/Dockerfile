# Build from the root of the repository: docker build -f apps/site/Dockerfile .
FROM node:22-bookworm-slim AS build
RUN npm install -g pnpm@10.32.1
WORKDIR /src
COPY package.json pnpm-workspace.yaml pnpm-lock.yaml ./
COPY apps/site/package.json apps/site/
RUN pnpm install --frozen-lockfile --filter @sitka/site
COPY SECURITY.md ./
COPY docs docs
COPY apps/site apps/site
RUN pnpm --filter @sitka/site build

FROM nginxinc/nginx-unprivileged:stable-alpine
COPY apps/site/nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /src/apps/site/dist /usr/share/nginx/html
