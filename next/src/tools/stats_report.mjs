// stats_report.mjs — 解析 test/load/stats_200.jsonl，出 200 人稳态判据数字。
// 口径：online ≥ -min-online(默认190) 的采样段为"稳态"；每图 tick_p99 取稳态内
// 最大值（最坏 5s 窗口），并给全局峰值单拍/判死/丢帧/断连计数。
// 用法：node tools/stats_report.mjs [--in=test/load/stats_200.jsonl] [--min-online=190]
const fs = await import('node:fs');
const args = Object.fromEntries(process.argv.slice(2).map(a => a.replace(/^--/, '').split(/=(.*)/s)));
const lines = fs.readFileSync(args.in || 'test/load/stats_200.jsonl', 'utf8').split('\n').filter(Boolean).map(l => JSON.parse(l));
const minOn = Number(args['min-online'] || 190);
const steady = lines.filter(l => l.online >= minOn);
if (!steady.length) { console.log(`无稳态段（online 峰值=${Math.max(...lines.map(l => l.online))} < ${minOn}）`); process.exit(0); }
const agg = new Map();
for (const l of steady) for (const m of l.maps) {
  if (!agg.has(m.k)) agg.set(m.k, { p: 0, tq: 0, p99: 0, mx: 0, slow: 0, drop: 0, sn: 0, smx: 0 });
  const a = agg.get(m.k);
  a.p = Math.max(a.p, m.p); a.tq = Math.max(a.tq, m.tq); a.p99 = Math.max(a.p99, m.p99 ?? 0);
  a.mx = Math.max(a.mx, m.mx); a.slow = Math.max(a.slow, m.slow); a.drop = Math.max(a.drop, m.drop);
  a.sn = Math.max(a.sn, m.sn); a.smx = Math.max(a.smx, m.smx);
}
const last = lines[lines.length - 1];
console.log(`采样 ${lines.length} 行 / 稳态(≥${minOn}人) ${steady.length} 行 · 覆盖 ${Math.round((steady.length ? steady[steady.length - 1].t - steady[0].t : 0) / 60000 * 10) / 10} 分钟`);
console.log(`总连接 ${last.conns} · 断连 ${last.disc} · 拒入 ${last.rej} · TLS失败 ${last.tlsf ?? 0}`);
console.log('| 图 | 在线 | tick均值ms | P99ms | 峰值单拍ms | slow拍 | 丢帧 | save次/最大ms |');
console.log('|---|---|---|---|---|---|---|---|');
let worstP99 = 0;
for (const [k, a] of [...agg.entries()].sort((x, y) => y[1].p99 - x[1].p99)) {
  worstP99 = Math.max(worstP99, a.p99);
  console.log(`| ${k} | ${a.p} | ${a.tq.toFixed(2)} | ${a.p99.toFixed(2)} | ${a.mx.toFixed(2)} | ${a.slow} | ${a.drop} | ${a.sn}/${a.smx.toFixed(0)} |`);
}
console.log(`\n判据「200 在线帧 50ms P99」：全局最坏 P99 = ${worstP99.toFixed(2)}ms → ${worstP99 <= 50 ? 'PASS' : 'FAIL'}`);
