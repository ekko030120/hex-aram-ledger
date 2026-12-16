import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  createSyncServer,
  getLanIpv4Addresses,
  normalizePublicOrigin,
  parseNonNegInt,
  parsePositiveInt,
} from './syncCore.mjs';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const projectRoot = path.resolve(__dirname, '..');

const publicOrigin = normalizePublicOrigin(
  process.env.PUBLIC_ORIGIN || process.env.PUBLIC_BASE_URL || ''
);
const deployMode =
  process.env.DEPLOY_MODE === 'cloud' ||
  process.env.NODE_ENV === 'production' ||
  Boolean(publicOrigin)
    ? 'cloud'
    : 'local';

const port = parsePositiveInt(process.env.PORT, 8787, 1);
const host =
  process.env.HOST || (deployMode === 'cloud' ? '127.0.0.1' : '0.0.0.0');
const trustProxy =
  process.env.TRUST_PROXY !== undefined
    ? process.env.TRUST_PROXY === 'true' || process.env.TRUST_PROXY === '1'
    : deployMode === 'cloud';

const dataDir =
  process.env.SYNC_DATA_DIR === 'memory'
    ? null
    : process.env.SYNC_DATA_DIR || path.join(__dirname, '.sync-data');

const maxRooms = parsePositiveInt(process.env.MAX_ROOMS, 500, 1);
const roomTtlDays = parseNonNegInt(process.env.ROOM_TTL_DAYS, 14);
const settledRoomTtlDays = parseNonNegInt(process.env.SETTLED_ROOM_TTL_DAYS, 7);
const maxSseClientsPerRoom = parsePositiveInt(process.env.MAX_SSE_PER_ROOM, 50, 1);
const maxTotalSseClients = parsePositiveInt(process.env.MAX_SSE_TOTAL, 1000, 1);
const heartbeatMs = parsePositiveInt(process.env.SSE_HEARTBEAT_MS, 15_000, 1_000);

const distDir = path.join(projectRoot, 'dist');
const hasDist = fs.existsSync(path.join(distDir, 'index.html'));
const downloadsDir =
  process.env.DOWNLOADS_DIR === 'none'
    ? null
    : process.env.DOWNLOADS_DIR || path.join(projectRoot, 'downloads');
const hasDownloads = Boolean(downloadsDir && fs.existsSync(downloadsDir));

const { server, closeAll } = createSyncServer({
  dataDir,
  staticDir: hasDist ? distDir : null,
  downloadsDir,
  deployMode,
  publicOrigin,
  trustProxy,
  maxRooms,
  roomTtlMs: roomTtlDays * 24 * 60 * 60 * 1000,
  settledRoomTtlMs: settledRoomTtlDays * 24 * 60 * 60 * 1000,
  maxSseClientsPerRoom,
  maxTotalSseClients,
  heartbeatMs,
});

server.listen(port, host, () => {
  console.log('');
  console.log('==============================================================');
  console.log(
    deployMode === 'cloud'
      ? '  海克斯大乱斗牧场算分 · 云端多桌实时统计与清分服务已启动'
      : '  海克斯大乱斗牧场算分 · 轻量多人实时联机同步服务已启动'
  );
  console.log('==============================================================');
  console.log(`  运行模式: ${deployMode} (trustProxy=${trustProxy})`);
  console.log(`  监听地址: http://${host}:${port}`);
  if (publicOrigin) {
    console.log(`  公网访问域名: ${publicOrigin}`);
  } else if (deployMode === 'cloud') {
    console.log('  公网域名: 自动跟随反向代理 / Cloudflare Tunnel 请求头');
  } else {
    const lans = getLanIpv4Addresses();
    for (const lan of lans) {
      console.log(`  局域网调试地址 (${lan.name}): http://${lan.address}:${port}`);
    }
  }
  console.log(
    `  静态前端托管: ${
      hasDist
        ? '已挂载 dist/ (单进程全栈托管 SPA + API + SSE)'
        : '未检测到 dist/ (请先执行 npm run build)'
    }`
  );
  console.log(
    `  多桌容量与清理: 最多 ${maxRooms} 桌 · 活跃留存 ${roomTtlDays} 天 / 归档留存 ${settledRoomTtlDays} 天`
  );
  console.log(`  房间数据持久化目录: ${dataDir ?? '非持久化临时模式'}`);
  console.log(
    `  桌面助手下载托管: ${
      hasDownloads
        ? `已挂载 /downloads/ (${downloadsDir})`
        : `待放置文件 (${downloadsDir ?? '已禁用'})`
    }`
  );
  console.log('==============================================================');
  console.log('');
});

function handleShutdown() {
  console.log('\n正在优雅关闭多桌统计同步服务...');
  closeAll().finally(() => process.exit(0));
}

process.on('SIGINT', handleShutdown);
process.on('SIGTERM', handleShutdown);
