// analyze_boss20.mjs — C3 世界 Boss 压测批专用分析：Boss 图 vs 普通图（同密度对照）。
// 与 stats_report.mjs 的"最坏窗口"口径互补，这里给：逐图 p99 的分布（中位/最大/样本数）、
// 按在线人数归一（p99/人·tick 均值 tq），并跑判据「Boss 图 P99 ≤ 普通图 +20%」。
// 用法：node tools/analyze_boss20.mjs --in=test/load/stats_boss20.jsonl [--boss=frostvalley] [--min-online=40]
const fs = await import('node:fs');
const args = Object.fromEntries(process.argv.slice(2).map(a => a.replace(/^--/, '').split(/=(.*)/s)));
const lines = fs.readFileSync(args.in || 'test/load/stats_boss20.jsonl', 'utf8').split('\n').filter(Boolean).map(l => JSON.parse(l));
const boss = args.boss || 'frostvalley';
const minOn = Number(args['min-online'] || 40);
const steady = lines.filter(l => l.online >= minOn);
const last = lines[lines.length - 1];
console.log(`采样 ${lines.length} 行 · 稳态(online≥${minOn}) ${steady.length} 行 · 覆盖 ${(steady.length ? (steady[steady.length - 1].t - steady[0].t) / 60000 : 0).toFixed(1)} 分钟`);
console.log(`总连接 ${last.conns} · 断连 ${last.disc} · 拒入 ${last.rej} · TLS失败 ${last.tlsf ?? 0} · 峰值单拍 ${Math.max(...lines.map(l => Math.max(...l.maps.map(m => m.mx)))).toFixed(1)}ms`);

const agg = new Map();
for (const l of steady) for (const m of l.maps) {
  if (!agg.has(m.k)) agg.set(m.k, { p: [], tq: [], p99: [], mx: [], slow: [], sn: [] });
  const a = agg.get(m.k);
  a.p.push(m.p); a.tq.push(m.tq); a.p99.push(m.p99 ?? 0); a.mx.push(m.mx); a.slow.push(m.slow); a.sn.push(m.sn);
}
const med = (xs) => { const s = [...xs].sort((x, y) => x - y); return s[s.length >> 1]; };
const max = (xs) => Math.max(...xs);
const rows = [];
for (const [k, a] of agg) {
  rows.push({ k, p: max(a.p), tqMax: max(a.tq), tqMed: med(a.tq), p99Med: med(a.p99), p99Max: max(a.p99), slow: max(a.slow), samples: a.p99.length });
}
rows.sort((x, y) => y.p99Max - x.p99Max);
console.log('\n| 图 | 人数 | tick均值ms(中位/最大) | P99ms(中位/最大) | slow拍峰值 | 稳态样本 |');
console.log('|---|---|---|---|---|---|');
for (const r of rows) console.log(`| ${r.k} | ${r.p} | ${r.tqMed.toFixed(3)} / ${r.tqMax.toFixed(3)} | ${r.p99Med.toFixed(2)} / ${r.p99Max.toFixed(2)} | ${r.slow} | ${r.samples} |`);

// 判据：Boss 图 P99 ≤ 普通图 +20%。同跑普通图只有 2~3 人（摊薄后），密度不可比；
// 普通图口径取"同密度对照跑"（tools/stats_base20 或 stats_200 里 25 人段）传入。
const b = rows.find((r) => r.k === boss);
if (!b) { console.log(`\n未找到 Boss 图 ${boss} 的稳态样本`); process.exit(1); }
const refs = (args.ref ? args.ref.split(',') : ['grassland', 'elfwood', 'cave', 'royalia', 'tower', 'sands', 'wasteland']);
for (const rf of refs) {
  const r = rows.find((x) => x.k === rf);
  if (!r) continue;
  const ratio = r.p99Max > 0 ? b.p99Max / r.p99Max : Infinity;
  console.log(`对照 ${boss}(${b.p}人) vs ${rf}(${r.p}人)：P99 ${b.p99Max.toFixed(2)}ms vs ${r.p99Max.toFixed(2)}ms = ×${ratio.toFixed(1)} ${ratio <= 1.2 ? '✔' : '✘(密度差 ' + b.p + ':' + r.p + '，同密度口径见 stats_200/25人段)'} · 均值 ${b.tqMax.toFixed(3)} vs ${r.tqMax.toFixed(3)}`);
}
console.log(`\n绝对余量：Boss 图最坏 P99 ${b.p99Max.toFixed(2)}ms / 帧预算 50ms = ${(b.p99Max / 50 * 100).toFixed(1)}% 占用${b.p99Max <= 50 ? '（预算内）' : '（超预算）'}`);
