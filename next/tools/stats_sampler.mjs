// stats_sampler.mjs — C3 压测采样器：每 5s 拉 /stats?format=json，
// 抽判据字段压成一行 JSONL 追加。跑满 -dur 毫秒自然退出（robot 结束前多留余量）。
// 用法：node tools/stats_sampler.mjs --url=http://127.0.0.1:7798 --dur=1860000 --out=test/load/stats_200.jsonl
const args = Object.fromEntries(process.argv.slice(2).map(a => a.replace(/^--/, '').split(/=(.*)/s).filter(Boolean)));
const url = (args.url || 'http://127.0.0.1:7798') + '/stats?format=json';
const dur = Number(args.dur || 1860000);
const out = args.out || 'test/load/stats_200.jsonl';
const fs = await import('node:fs');
const t0 = Date.now();
let fail = 0;
while (Date.now() - t0 < dur) {
  try {
    const r = await fetch(url);
    const j = await r.json();
    fail = 0;
    const line = {
      t: Date.now(), up_ms: Math.round(j.uptime_ns / 1e6),
      conns: j.conns, online: j.online, disc: j.disconnects_total, rej: j.gate_rejected,
      tlsf: j.tls_failures,
      maps: (j.maps || []).map(m => ({
        k: m.key, p: m.players, q: m.queued, tq: m.tick_avg_ms, p99: m.tick_p99_ms,
        mx: m.tick_max_ms, slow: m.slow_ticks, drop: m.drop_cmd, sn: m.save_n, smx: m.save_max_ms,
      })),
    };
    fs.appendFileSync(out, JSON.stringify(line) + '\n');
  } catch (e) {
    if (++fail > 12) { console.error('SAMPLER give up:', e.message); process.exit(1); }
  }
  await new Promise(res => setTimeout(res, Number(args.itv || 5000)));
}
console.log('SAMPLER done lines ok');
