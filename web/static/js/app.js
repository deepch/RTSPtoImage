// RTSPtoImage viewer. Reads the MJPEG stream of a camera from config.json
// (window.MJPEG) or of an RTSP URL (window.RTSP_URL, registered with
// GET /stream/url) with fetch, so that it can show errors, the frame rate
// and stalls, which a plain <img> cannot. Reconnects when the stream ends.
(() => {
  const $ = (id) => document.getElementById(id);
  const picture = $('picture');
  const stage = $('stage');
  const logBox = $('log');
  const name = window.STREAM;
  const rtspURL = window.RTSP_URL;

  let session = 0;
  let abort = null;
  let retry = null;
  let current = null; // the shown JPEG as a Blob
  let frames = 0; // pictures received, for the frame rate
  let bytes = 0;
  let lastFrame = 0;

  const log = (msg) => {
    logBox.textContent += new Date().toLocaleTimeString() + '  ' + msg + '\n';
    logBox.scrollTop = logBox.scrollHeight;
  };

  const pill = (id, text) => {
    $(id).textContent = text;
    $(id).classList.toggle('hidden', !text);
  };

  // state: connecting | live | error
  const STATES = {
    connecting: { dot: 'bg-amber-400', text: 'CONNECTING', net: 'bg-amber-50 text-amber-700', nav: 'bg-amber-400' },
    live: { dot: 'bg-red-500 animate-pulse', text: 'LIVE', net: 'bg-green-50 text-green-700', nav: 'bg-green-500' },
    error: { dot: 'bg-slate-400', text: 'OFFLINE', net: 'bg-red-50 text-red-700', nav: 'bg-red-500' },
  };
  const setState = (state, label) => {
    const s = STATES[state];
    stage.dataset.state = state;
    $('badge-dot').className = 'size-1.5 rounded-full ' + s.dot;
    $('badge-text').textContent = s.text;
    $('net').className = 'rounded-md px-2 py-1 font-medium ' + s.net;
    $('net').textContent = label || state;
    if (state !== 'live') { pill('fps', ''); pill('rate', ''); }
    const nav = $('nav-dot');
    if (nav) nav.className = 'size-2 shrink-0 rounded-full ' + s.nav;
  };

  // Hide the password when showing a URL.
  if (rtspURL) {
    try {
      const u = new URL(rtspURL);
      if (u.password) u.password = '•••';
      $('title').textContent = u.toString();
    } catch { /* not parseable, keep as is */ }
  }

  const fail = (why, title) => {
    session++;
    if (abort) { abort.abort(); abort = null; }
    log(why + ', reconnecting in 3s');
    $('error-text').textContent = why;
    $('error-title').textContent = title || "Can't reach the camera";
    setState('error', 'offline');
    if (retry) return;
    retry = setTimeout(() => { retry = null; start(); }, 3000);
  };

  const setLink = (id, path) => {
    const a = $(id);
    a.href = path;
    a.textContent = new URL(path, location.href).href;
  };

  async function links() {
    if (!rtspURL) return { mjpeg: window.MJPEG, snapshot: window.SNAPSHOT };
    const res = await fetch('/stream/url?url=' + encodeURIComponent(rtspURL));
    const body = await res.json().catch(() => ({ error: res.statusText }));
    if (!res.ok) throw new Error(body.error || res.statusText);
    return body;
  }

  const show = (jpeg) => {
    const url = URL.createObjectURL(jpeg);
    const old = picture.src;
    picture.onload = () => {
      if (old.startsWith('blob:')) URL.revokeObjectURL(old);
      pill('res', picture.naturalWidth + '×' + picture.naturalHeight);
      if (stage.dataset.state !== 'live') { setState('live', 'MJPEG'); log('first picture'); }
    };
    picture.src = url;
    current = jpeg;
    frames++;
    bytes += jpeg.size;
    lastFrame = performance.now();
    pill('size', jpeg.size >= 1e6 ? (jpeg.size / 1e6).toFixed(1) + ' MB' : Math.round(jpeg.size / 1000) + ' kB');
  };

  // Reads multipart/x-mixed-replace: every part has a Content-Length.
  async function read(body, id) {
    const reader = body.getReader();
    let buf = new Uint8Array(0);
    const sep = [13, 10, 13, 10];
    const find = (b) => {
      outer: for (let i = 0; i + 3 < b.length; i++) {
        for (let j = 0; j < 4; j++) if (b[i + j] !== sep[j]) continue outer;
        return i;
      }
      return -1;
    };
    for (;;) {
      const { value, done } = await reader.read();
      if (done || id !== session) return;
      const next = new Uint8Array(buf.length + value.length);
      next.set(buf);
      next.set(value, buf.length);
      buf = next;
      for (;;) {
        const end = find(buf);
        if (end < 0) break;
        const head = new TextDecoder().decode(buf.subarray(0, end));
        const m = /content-length:\s*(\d+)/i.exec(head);
        if (!m) throw new Error('part without Content-Length');
        const len = Number(m[1]);
        if (buf.length < end + 4 + len) break;
        show(new Blob([buf.slice(end + 4, end + 4 + len)], { type: 'image/jpeg' }));
        buf = buf.slice(end + 4 + len);
      }
    }
  }

  async function start() {
    clearTimeout(retry);
    retry = null;
    const id = ++session;
    if (abort) abort.abort();
    abort = new AbortController();
    setState('connecting', 'connecting');
    let l;
    try {
      l = await links();
    } catch (e) {
      fail(e.message);
      return;
    }
    if (id !== session) return;
    setLink('link-mjpeg', l.mjpeg);
    setLink('link-snapshot', l.snapshot);
    log('GET ' + l.mjpeg);
    try {
      // The server answers once the first picture is decoded.
      const res = await fetch(l.mjpeg, { signal: abort.signal, cache: 'no-store' });
      if (!res.ok) {
        const why = (await res.text()).trim() || res.statusText;
        fail(why + ' (' + res.status + ')', res.status === 415 ? 'Codec not supported' : res.status === 404 ? 'No such camera' : undefined);
        return;
      }
      await read(res.body, id);
      if (id === session) fail('the stream ended');
    } catch (e) {
      if (id === session && e.name !== 'AbortError') fail(e.message);
    }
  }

  // Frame rate and bitrate, once a second.
  const samples = [];
  setInterval(() => {
    samples.push([frames, bytes]);
    if (samples.length > 4) samples.shift();
    if (stage.dataset.state !== 'live' || samples.length < 2) return;
    const n = samples.length - 1;
    const fps = (samples[n][0] - samples[0][0]) / n;
    const mbps = ((samples[n][1] - samples[0][1]) * 8) / n / 1e6;
    pill('fps', (fps >= 10 ? Math.round(fps) : fps.toFixed(1)) + ' fps');
    pill('rate', mbps >= 1 ? mbps.toFixed(1) + ' Mb/s' : Math.round(mbps * 1000) + ' kb/s');
  }, 1000);

  // No picture for a while: the camera is gone, the server reconnects.
  setInterval(() => {
    const st = stage.dataset.state;
    const quiet = performance.now() - lastFrame > Math.max(3000, 3000 / (window.FPS || 5));
    if (st === 'live' && quiet) { setState('connecting', 'waiting for camera'); log('no new picture'); }
    else if (st === 'connecting' && lastFrame && !quiet) setState('live', 'MJPEG');
  }, 500);

  $('btn-retry').addEventListener('click', start);
  $('btn-full').addEventListener('click', () => {
    if (document.fullscreenElement) document.exitFullscreen();
    else if (stage.requestFullscreen) stage.requestFullscreen();
    else if (stage.webkitRequestFullscreen) stage.webkitRequestFullscreen();
  });
  $('btn-snap').addEventListener('click', () => {
    if (!current) return;
    const a = document.createElement('a');
    a.download = (name || 'camera') + '-' + new Date().toISOString().replace(/[:.]/g, '-') + '.jpg';
    a.href = URL.createObjectURL(current);
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  });
  picture.addEventListener('dblclick', () => $('btn-full').click());
  for (const b of document.querySelectorAll('[data-copy]')) {
    b.addEventListener('click', async () => {
      try {
        await navigator.clipboard.writeText($(b.dataset.copy).href);
        b.textContent = 'Copied';
        setTimeout(() => { b.textContent = 'Copy'; }, 1500);
      } catch { /* clipboard needs https or localhost */ }
    });
  }

  addEventListener('keydown', (e) => {
    if (e.key === '/' && $('url') && document.activeElement.tagName !== 'INPUT') {
      e.preventDefault();
      $('url').focus();
    }
  });

  start();
})();
