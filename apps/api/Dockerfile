# Build from the root of the repository: docker build -f apps/api/Dockerfile .
FROM node:22-bookworm-slim AS build
RUN npm install -g pnpm@10.32.1
WORKDIR /src
COPY package.json pnpm-workspace.yaml pnpm-lock.yaml ./
COPY apps/api/package.json apps/api/
COPY apps/ui/package.json apps/ui/
COPY apps/web-auth/package.json apps/web-auth/
COPY apps/web-admin/package.json apps/web-admin/
RUN pnpm install --frozen-lockfile
ENV NEXT_TELEMETRY_DISABLED=1
COPY apps apps
RUN pnpm -r build && pnpm --filter @sitka/api deploy --prod --legacy /out && cp -r apps/api/dist /out/ \
    && mkdir /out/web && cp -r apps/web-auth/out /out/web/auth && cp -r apps/web-admin/out /out/web/admin

FROM node:22-bookworm-slim
ENV NODE_ENV=production
WORKDIR /app
COPY --from=build /out ./
USER node
CMD ["node", "dist/src/main-public.js"]
