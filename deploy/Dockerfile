ARG NODE_IMAGE=node:22-alpine
FROM ${NODE_IMAGE}

WORKDIR /app

# Copy only zero-dependency server runtime and prebuilt static frontend bundle.
# This avoids running Vite/TypeScript builds or npm install on a 2C2G server.
COPY server/index.mjs server/syncCore.mjs ./server/
COPY dist ./dist

RUN mkdir -p /app/data /app/downloads && chown -R node:node /app

USER node

ENV NODE_ENV=production \
    DEPLOY_MODE=cloud \
    HOST=0.0.0.0 \
    PORT=8787 \
    TRUST_PROXY=true \
    SYNC_DATA_DIR=/app/data \
    DOWNLOADS_DIR=/app/downloads \
    MAX_ROOMS=500 \
    ROOM_TTL_DAYS=14 \
    SETTLED_ROOM_TTL_DAYS=7 \
    SSE_HEARTBEAT_MS=15000 \
    TZ=Asia/Shanghai

EXPOSE 8787

HEALTHCHECK --interval=20s --timeout=5s --retries=3 --start-period=10s \
  CMD wget -q -O - http://127.0.0.1:8787/api/health >/dev/null 2>&1 || exit 1

CMD ["node", "server/index.mjs"]
