// RTSPtoWSMP4f player. Plays a stream from config.json (window.STREAM) or an
// arbitrary RTSP URL (window.RTSP_URL) from a WebSocket that sends:
//   1. one message: byte 9 + the MIME codecs, e.g. "avc1.64001F,mp4a.40.2"
//   2. the fMP4 init segment
//   3. one fMP4 fragment per video frame
// The fragments go into Media Source Extensions. The player stays close to
// the live edge and reconnects when the connection drops.
(() => {
  const $ = (id) => document.getElementById(id);
  const video = $('video');
  const stage = $('stage');
  const logBox = $('log');
  const name = window.STREAM;
  const rtspURL = window.RTSP_URL;
  // iOS 17.1+ has ManagedMediaSource only; it needs remote playback off.
  const MS = window.ManagedMediaSource || window.MediaSource;
  if (window.ManagedMediaSource) video.disableRemotePlayback = true;

  let ws = null;
  let retry = null;
  let session = 0;
  let bytes = 0;
  let lastMsg = 0; // time of the newest WebSocket message
  let stalled = false;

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
    if (state !== 'live') { pill('rate', ''); pill('lag', ''); }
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

  const ERRORS = {
    4404: "Stream not found",
    4415: "Codec not supported",
    4429: "Too many viewers",
    4502: "Can't reach the camera",
  };

  const fail = (why, title) => {
    stalled = false;
    session++; // ignore the rest of this connection
    if (ws) { ws.close(); ws = null; }
    log(why + ', reconnecting in 3s');
    $('error-text').textContent = why;
    $('error-title').textContent = title || "Can't reach the camera";
    setState('error', 'offline');
    if (retry) return;
    retry = setTimeout(() => { retry = null; start(); }, 3000);
  };

  // Human names for the codecs pill.
  const codecName = (c) => {
    if (c.startsWith('avc1')) return 'H.264';
    if (c.startsWith('hvc1') || c.startsWith('hev1')) return 'H.265';
    if (c.startsWith('mp4a')) return 'AAC';
    if (c === 'opus') return 'Opus';
    return c;
  };

  function start() {
    clearTimeout(retry);
    retry = null;
    const id = ++session;
    if (ws) ws.close();
    if (video.src) URL.revokeObjectURL(video.src);
    setState('connecting', 'connecting');

    const ms = new MS();
    const queue = [];
    let sb = null;
    video.src = URL.createObjectURL(ms);

    // Append in order; trim what was played so the buffer never fills up.
    const pump = () => {
      if (!sb || sb.updating || id !== session) return;
      const end = sb.buffered.length ? sb.buffered.end(sb.buffered.length - 1) : 0;
      if (sb.buffered.length && video.currentTime - sb.buffered.start(0) > 30) {
        sb.remove(0, video.currentTime - 10);
        return;
      }
      if (queue.length) {
        try {
          sb.appendBuffer(queue.shift());
        } catch (e) {
          if (e.name === 'QuotaExceededError' && end) sb.remove(0, video.currentTime - 2);
          else fail('append: ' + e.message, "Can't play this stream");
        }
      }
    };

    ms.addEventListener('sourceopen', () => {
      const proto = location.protocol === 'https:' ? 'wss://' : 'ws://';
      const path = name
        ? '/stream/ws/' + encodeURIComponent(name)
        : '/stream/ws?url=' + encodeURIComponent(rtspURL);
      const sock = new WebSocket(proto + location.host + path);
      ws = sock;
      sock.binaryType = 'arraybuffer';
      sock.onopen = () => log('websocket open');
      sock.onmessage = (e) => {
        if (id !== session) return;
        const data = new Uint8Array(e.data);
        bytes += data.byteLength;
        lastMsg = performance.now();
        if (!sb) {
          if (data[0] !== 9) return;
          const codecs = new TextDecoder().decode(data.slice(1));
          const mime = 'video/mp4; codecs="' + codecs + '"';
          log('codecs ' + codecs);
          pill('tracks', codecs.split(',').map(codecName).join(' + '));
          const audio = /mp4a|opus/.test(codecs);
          $('btn-sound').classList.toggle('hidden', !audio);
          $('btn-sound').classList.toggle('grid', audio);
          if (!MS.isTypeSupported(mime)) {
            const h265 = /hvc1|hev1/.test(codecs);
            sock.close();
            fail(mime + (h265 ? ': this browser has no H.265 decoder' : ''), "This browser can't play the stream");
            return;
          }
          sb = ms.addSourceBuffer(mime);
          sb.mode = 'segments';
          sb.addEventListener('updateend', pump);
          sb.addEventListener('error', () => fail('source buffer error', "Can't play this stream"));
          return;
        }
        queue.push(data);
        pump();
      };
      sock.onclose = (e) => {
        if (id !== session) return;
        const why = e.reason || (e.code === 1006 ? 'Connection lost' : 'Closed (' + e.code + ')');
        fail(why, ERRORS[e.code]);
      };
    }, { once: true });
  }

  // Keep near the live edge: jump when far behind, speed up a little when
  // slightly behind. Background tabs stop playing; this also catches up.
  // While the server reconnects to the camera the WebSocket stays open but
  // quiet; show that instead of a frozen LIVE picture.
  setInterval(() => {
    const quiet = performance.now() - lastMsg;
    if (stage.dataset.state === 'live' && quiet > 3000) {
      stalled = true;
      setState('connecting', 'waiting for camera');
      log('no data from the camera');
    } else if (stalled && stage.dataset.state === 'connecting' && quiet < 1000) {
      stalled = false;
      setState('live', 'websocket');
      log('camera is back');
    }
  }, 500);

  setInterval(() => {
    if (stage.dataset.state !== 'live' || !video.buffered.length) return;
    const end = video.buffered.end(video.buffered.length - 1);
    const lag = end - video.currentTime;
    if (lag > 3) video.currentTime = end - 0.2;
    else video.playbackRate = lag > 0.8 ? 1.1 : 1;
    pill('lag', lag.toFixed(1) + ' s');
    if (video.paused && !document.hidden) video.play().catch(() => {});
  }, 500);

  // Download rate, once a second.
  let lastBytes = 0;
  setInterval(() => {
    if (stage.dataset.state !== 'live') return;
    const mbps = ((bytes - lastBytes) * 8) / 1e6;
    lastBytes = bytes;
    pill('rate', mbps >= 1 ? mbps.toFixed(1) + ' Mb/s' : Math.round(mbps * 1000) + ' kb/s');
  }, 1000);

  // Some browsers fire only one of these for a muted autoplaying stream.
  for (const ev of ['playing', 'loadeddata']) video.addEventListener(ev, () => {
    if (stage.dataset.state !== 'live') { setState('live', 'websocket'); log('playing'); }
  });
  video.addEventListener('resize', () => {
    if (video.videoWidth) pill('res', video.videoWidth + '×' + video.videoHeight);
  });
  video.addEventListener('error', () => {
    const err = video.error;
    fail('video: ' + (err && err.message ? err.message : 'decode error'), "Can't play this stream");
  });

  // Browsers autoplay only muted video; sound needs a click.
  const showSound = () => {
    $('icon-muted').classList.toggle('hidden', !video.muted);
    $('icon-sound').classList.toggle('hidden', video.muted);
    $('btn-sound').title = $('btn-sound').ariaLabel = video.muted ? 'Unmute' : 'Mute';
  };
  $('btn-sound').addEventListener('click', () => { video.muted = !video.muted; showSound(); });
  video.addEventListener('volumechange', showSound);

  $('btn-retry').addEventListener('click', start);
  $('btn-full').addEventListener('click', () => {
    if (document.fullscreenElement) document.exitFullscreen();
    else if (stage.requestFullscreen) stage.requestFullscreen();
    else if (video.webkitEnterFullscreen) video.webkitEnterFullscreen(); // iOS Safari
  });
  $('btn-pip').addEventListener('click', () => {
    if (document.pictureInPictureElement) document.exitPictureInPicture();
    else if (video.requestPictureInPicture) video.requestPictureInPicture().catch((e) => log('pip: ' + e.message));
  });
  $('btn-snap').addEventListener('click', () => {
    if (!video.videoWidth) return;
    const c = document.createElement('canvas');
    c.width = video.videoWidth;
    c.height = video.videoHeight;
    c.getContext('2d').drawImage(video, 0, 0);
    const a = document.createElement('a');
    a.download = (name || 'camera') + '-' + new Date().toISOString().replace(/[:.]/g, '-') + '.png';
    a.href = c.toDataURL('image/png');
    a.click();
  });
  video.addEventListener('dblclick', () => $('btn-full').click());

  // "/" focuses the URL field.
  addEventListener('keydown', (e) => {
    if (e.key === '/' && $('url') && document.activeElement.tagName !== 'INPUT') {
      e.preventDefault();
      $('url').focus();
    }
  });

  if (!MS) {
    $('error-title').textContent = "This browser can't play the stream";
    $('error-text').textContent = 'Media Source Extensions are not available';
    setState('error', 'unsupported');
    return;
  }
  start();
})();
