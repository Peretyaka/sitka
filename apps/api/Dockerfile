# Збирати з кореня репозиторію: docker build -f apps/api/Dockerfile .
FROM node:22-bookworm-slim AS build
RUN npm install -g pnpm@10.32.1
WORKDIR /src
COPY package.json pnpm-workspace.yaml pnpm-lock.yaml ./
COPY apps/api/package.json apps/api/
RUN pnpm install --frozen-lockfile --filter @sitka/api
COPY apps/api apps/api
RUN pnpm --filter @sitka/api build && pnpm --filter @sitka/api deploy --prod --legacy /out && cp -r apps/api/dist /out/

FROM node:22-bookworm-slim
ENV NODE_ENV=production
WORKDIR /app
COPY --from=build /out ./
USER node
CMD ["node", "dist/src/main-public.js"]
