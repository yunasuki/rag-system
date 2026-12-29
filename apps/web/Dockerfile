FROM node:26.15.1-alpine

WORKDIR /app
RUN npm install --global npm@12.2.3 \
    && npm install --global --allow-scripts=pnpm pnpm@12.31.0

COPY apps/web/package.json apps/web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile

COPY apps/web/ ./
RUN pnpm build
EXPOSE 5173
CMD ["pnpm", "preview", "--host", "0.0.0.0", "--port", "5173"]
