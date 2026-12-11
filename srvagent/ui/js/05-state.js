// ---------- состояние ----------
const S = {
  tab: store.get('tab', 'overview'), paused: false, ov: null,
  procs: [], socks: [], states: {}, services: [], docker: null,
  traffic: null, flows: null, trSub: store.get('trSub', 'flows'),
  pk: {since: 0, rows: [], paused: false, init: false},
  collapsed: new Set(store.get('collapsed', [])), docker: null, images: null, showImages: false, drTimer: null,
  ssh: null, fw: null, logFiles: null,
  ovZoom: null, zhist: null, ovRange: store.get('ovRange', '10m'), hist: null, histT: 0, certs: null, certT: 0, ipi: null, ipT: 0,
  xray: null, fs: null, edDirty: false, term: null, xui: null, xuiT: 0,
};
