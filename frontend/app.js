// GoTranslate 前端：Wails v2 bindings。
// Wails 把 Bind 的方法掛在 window.go.<package>.<Struct>.<Method>。
// 包名 = Go struct 的 import path（gotranslate/internal/app），不是 "main"。
// 這裡用動態偵測：掃 window.go 找到第一個含 App 方法的 package key。
// Wails 執行時才注入 window.go（比 DOMContentLoaded 早，但 init 仍要等它就緒）。
function findApp() {
  const g = window.go;
  if (!g) return null;
  // 1) 先試已知的 import path
  const known = ["gotranslate/internal/app", "internal/app", "app", "main"];
  for (const pkg of known) {
    if (g[pkg] && g[pkg].App && typeof g[pkg].App.GetConfig === "function") return g[pkg].App;
  }
  // 2) 動態掃：找到第一個有 GetConfig 方法的 struct
  for (const pkg of Object.keys(g)) {
    for (const structName of Object.keys(g[pkg] || {})) {
      const s = g[pkg][structName];
      if (s && typeof s.GetConfig === "function") return s;
    }
  }
  return null;
}

function A(name, ...args) {
  const app = findApp();
  if (app && typeof app[name] === "function") {
    return app[name](...args);
  }
  return Promise.reject(new Error("window.go 未初始化（Wails 執行時才注入）"));
}

// 未處理的 JS 錯誤全寫進 go.log（[frontend]）：GUI 版沒有 devtools，
// 「按鈕全沒反應」這類執行期中斷從日誌就能看出來。
window.addEventListener("error", (e) => {
  try { A("LogFrontend", "JS error: " + (e.message || "?") + " @ " + (e.filename||"") + ":" + (e.lineno||"?")); } catch (_) {}
});
window.addEventListener("unhandledrejection", (e) => {
  const r = e.reason;
  try { A("LogFrontend", "unhandled rejection: " + ((r && r.message) || String(r))); } catch (_) {}
});

// 輪詢等待 Wails binding 就緒（最多 ~10 秒），再跑 init。
function waitForWails(cb) {
  const start = Date.now();
  const tick = () => {
    if (findApp()) { cb(); return; }
    if (Date.now() - start > 10000) {
      console.warn("等待 Wails binding 超時，仍執行 init");
      cb();
      return;
    }
    setTimeout(tick, 80);
  };
  tick();
}

const $ = (s) => document.querySelector(s);
const $$ = (s) => Array.from(document.querySelectorAll(s));

// Wails 以 JSON tag（snake_case）回傳 Go struct，前端統一轉成 PascalCase 欄位，
// 否則 cfg.AutoTranslate / cfg.Services 等永遠是 undefined，表單會空白並被空值覆蓋。
function normalizeCfg(c) {
  if (!c) return {};
  const pick = (a, b) => (c[a] !== undefined ? c[a] : c[b]);
  const out = {
    ...c,
    Language: pick("language", "Language") || "zh-TW",
    AutoTranslate: pick("auto_translate", "AutoTranslate"),
    NaturalMode: pick("natural_mode", "NaturalMode") === true,
    AlwaysOnTop: pick("always_on_top", "AlwaysOnTop") === true,
    SourceLang: pick("source_lang", "SourceLang"),
    TargetLang: pick("target_lang", "TargetLang"),
    FontFamily: pick("font_family", "FontFamily") || "",
    Zoom: pick("ui_zoom", "Zoom") || 1,
    HistoryLimit: pick("history_limit", "HistoryLimit"),
    RunAtStartup: pick("run_at_startup", "RunAtStartup") === true,
    StartupMode: pick("startup_mode", "StartupMode") || "window",
    HotkeyMain: pick("hotkey_main", "HotkeyMain") || "Alt+=",
    HotkeyShot: pick("hotkey_shot", "HotkeyShot") || "Alt+-",
    CloseBehavior: pick("close_behavior", "CloseBehavior") || "ask",
  };
  const services = pick("services", "Services") || {};
  out.Services = {};
  for (const [name, s] of Object.entries(services)) {
    out.Services[name] = {
      ...s,
      Enabled: s.enabled !== undefined ? s.enabled : s.Enabled,
      Key: s.key !== undefined ? s.key : s.Key,
      Endpoint: s.endpoint !== undefined ? s.endpoint : s.Endpoint,
      Region: s.region !== undefined ? s.region : s.Region,
    };
  }
  const ollama = pick("ollama", "Ollama") || {};
  out.Ollama = {
    ...ollama,
    BaseURL: ollama.base_url !== undefined ? ollama.base_url : ollama.BaseURL,
    Model: ollama.model !== undefined ? ollama.model : ollama.Model,
  };
  out.OcrEngine = pick("ocr_engine", "OcrEngine") || "windows";
  const llm = pick("llm", "LLM") || {};
  out.LLM = {
    ...llm,
    BaseURL: llm.base_url !== undefined ? llm.base_url : llm.BaseURL,
    APIKey: llm.api_key !== undefined ? llm.api_key : llm.APIKey,
    Model: llm.model !== undefined ? llm.model : llm.Model,
  };
  const tts = pick("tts", "TTS") || {};
  out.TTS = {
    ...tts,
    Engine: tts.engine !== undefined ? tts.engine : tts.Engine,
    VoiceMode: tts.voice_mode !== undefined ? tts.voice_mode : tts.VoiceMode,
    Voice: tts.voice !== undefined ? tts.voice : tts.Voice,
    VoiceZh: tts.voice_zh !== undefined ? tts.voice_zh : tts.VoiceZh,
    VoiceEn: tts.voice_en !== undefined ? tts.voice_en : tts.VoiceEn,
    VoiceJa: tts.voice_ja !== undefined ? tts.voice_ja : tts.VoiceJa,
    EdgeVoice: tts.edge_voice !== undefined ? tts.edge_voice : tts.EdgeVoice,
    Player: tts.player !== undefined ? tts.player : tts.Player,
    Speed: tts.speed !== undefined ? tts.speed : tts.Speed,
  };
  return out;
}

async function getConfig() {
  return normalizeCfg(await A("GetConfig"));
}

// 視窗寬度固定，高度由內容即時決定（見 fitWindowHeight）。
const WINDOW_WIDTH = 400;
const MIN_WINDOW_HEIGHT = 260;

// 依目前實際內容高度調整視窗高度。
// 內容高度 = 固定部分（工具列/輸入框/語言列）+ 已勾選服務列 + 展開的翻譯結果。
// 服務增減、結果展開、輸入文字都會觸發；用 debounce + rAF 合併連續變動。
// 顯式計算所需高度 = 上方四個固定欄位 + N 個勾選服務列 + M 個展開的結果欄。
// 結果欄是 .svc 的子元素、展開時會撐高 .svc，故算 .svc.offsetHeight 即已包含。
function computeContentHeight() {
  const app = $(".app");
  if (!app) return 0;
  let h = 16;                       // .app 上下 padding 8+8
  h += 8 * 3;                       // 四個區塊之間 3 個 gap
  [$(".toolbar"), $(".source-area"), $(".lang-row")].forEach(el => {
    if (el) h += el.offsetHeight;   // 工具列／輸入區（含動作列）／語言列
  });
  $$(".svc:not(.hidden)").forEach(el => {
    h += el.offsetHeight + 6;       // 每個勾選服務列（含展開結果欄）+ 列間 gap
  });
  return Math.ceil(h);
}

let fitTimer = null;
let detectTimer = null;
// 看門狗基準：內容高度真正變化才補算，避免 clamped 後 content>inner 成永久狀態、
// 每 400ms 轟炸 SetSize（「停止後還在跑、視窗抖動」即此循環）。
let lastWatchContent = 0;

// 統一的精確調整：任何變動（翻譯、設定勾選、結果展開/收起）都重新計算
// 「上方固定欄位 + 所有顯示的服務 banner + 其結果欄」並設定視窗高度。
// selectOpenGuard：下拉清單展開時（select 獲焦）暫停自動調高 —
// 視窗大小一變，原生下拉視口就關閉（「展開就彈回去」），2026-12-16 事故。
// 目前套用的介面放大倍率（documentElement.style.zoom）。fit 計算用。
// 未放大時 style.zoom 為空 → 回 1。
function effectiveZoom() {
  const z = parseFloat(document.documentElement.style.zoom);
  return isFinite(z) && z > 0 ? z : 1;
}

function selectIsActive() {
  const ae = document.activeElement;
  return !!(ae && ae.tagName === "SELECT");
}

async function fitWindowHeightExact() {
  // 設定頁面開啟時不自動調整高度，避免下拉選單等操作導致視窗彈回
  if ($("#settingPanel").style.display === "flex") return;
  // 內建截圖全屏選區期間不調整視窗，避免看門狗把全屏拉回內容高度
  if (shotActive) return;
  // 語言下拉展開中不調視窗，原生下拉才會保持開啟
  if (selectIsActive()) return;
  await new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)));
  const z = effectiveZoom(); // 介面放大倍率：innerHeight/offsetHeight 是未放大 CSS px(=DIP)，
  // 真實渲染 = 邏輯 × z（headless Edge 實證）。window 高度要按渲染後值撐開，否則放大時底部裁切。
  const content = Math.ceil(computeContentHeight() * z); // 傳 Go 的內容高度（渲染後 DIP）
  const avail = Math.round(screen.availHeight || 0);
  // clamped = 權威值：Go 端把視窗外框卡到「螢幕可用高度」時回 true，代表內容
  // 放不進視口、必然溢出。不靠 WebView 可能回 0 的 screen.availHeight。
  let clamped = false;
  try {
    // inner 傳「未放大」window.innerHeight（=DIP）：Go 用它反推標題列 chrome（outer−inner，皆 DIP）。
    clamped = !!(await A("FitWindowHeight", content, window.innerHeight, avail));
  } catch (e) { /* binding 尚未就緒 */ }
  // 等視窗 resize 穩定（兩幀），innerHeight 反映 clamp 後的實際視口。
  await new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)));
  // 需滾動：Go 已卡視窗（clamped），或「渲染後內容」比「未放大視口」高（未卡住的兜底）。
  const needScroll = clamped || content > window.innerHeight + 4;
  document.body.classList.toggle("svc-scroll", needScroll);
  // 收斂不靠 CSS flex cascade（實測 srH=srScroll → flex 鏈沒生效）。
  // 改 inline 像素高直接鎖死 serviceRows：盒高 = 視口高 − 上方固定列實量 top − 底 padding，
  // 內容高過盒高 → overflow-y:auto 必現滾動條。.app 同步鎖視口高，固定列不動。
  const app = $(".app");
  const sr = document.getElementById("serviceRows");
  if (needScroll) {
    // innerHeight 是未縮放物理客戶區 px；style.height 是 CSS px（渲染再 ×z）。
    // 鎖視口高：innerHeight/z CSS px → 渲染 = 剛好滿客戶區。
    const z2 = effectiveZoom();
    if (app) { app.style.height = (window.innerHeight / z2) + "px"; app.style.minHeight = "0"; }
    if (sr) {
      // getBoundingClientRect 是渲染後 px（×z）；除以 z 換回 CSS px 再算盒高。
      const topLogical = sr.getBoundingClientRect().top / z2;
      sr.style.height = Math.max(120, Math.floor(window.innerHeight / z2 - topLogical - 8)) + "px";
      sr.style.overflowY = "auto";
    }
  } else {
    if (app) { app.style.height = ""; app.style.minHeight = ""; }
    if (sr) { sr.style.height = ""; sr.style.overflowY = ""; }
  }
  logFitJs(content, window.innerHeight, needScroll, clamped, document.getElementById("serviceRows"));
}

let fitJsLogT = 0;
// [fit-js] 節流日誌（每 2 秒一筆）：needScroll 與 serviceRows 實際
// clientHeight(srH)/scrollHeight(srScroll)。srScroll>srH 代表元素可捲、滾動條應現。
function logFitJs(content, inner, needScroll, clamped, sr) {
  const now = Date.now();
  if (now - fitJsLogT < 2000) return;
  fitJsLogT = now;
  try {
    A("LogFrontend", "[fit-js] content=" + content + " inner=" + inner +
      " needScroll=" + needScroll + " clamped=" + clamped +
      " srH=" + (sr ? sr.clientHeight : "?") + " srScroll=" + (sr ? sr.scrollHeight : "?"));
  } catch (_) {}
}

function fitWindowHeight() {
  if ($("#settingPanel").style.display === "flex") return;
  if (selectIsActive()) return;
  clearTimeout(fitTimer);
  fitTimer = setTimeout(fitWindowHeightExact, 60);
}

// 相容舊呼叫：翻譯完成後立即精確重算
const fitWindowHeightNow = fitWindowHeightExact;

// 看門狗：定期確認內容高度與視窗一致，補足任何漏發的變動。
function startHeightWatch() {
  setInterval(() => {
    if ($("#settingPanel").style.display === "flex") return;
    // 下拉清單展開中（select 聚焦）不調視窗，否則視口變動會把原生下拉關閉
    if (selectIsActive()) return;
    // 卡屏捲動模式：視窗已鎖死、內容溢出是預期狀態（服務列內部滾動），
    // 不輪詢重算（避免每 400ms 轟炸 SetSize 造成視窗抖動／回彈）。
    // 內容變化（展開/收結果欄）由 translateNow / toggle 主動觸發 fit，不靠看門狗。
    if (document.body.classList.contains("svc-scroll")) return;
    const content = computeContentHeight() * effectiveZoom(); // ×z 換渲染後高度，與 innerHeight（不隨 zoom 變）同單位
    if (Math.abs(content - window.innerHeight) > 2) fitWindowHeightExact();
  }, 400);
}

const state = {
  autoTranslate: true,
  clipWatch: false,
  service: "auto",
  histIndex: -1,
  hist: [],
  cfg: null,
};

let cfgLoaded = false;

async function init() {
  try {
    await initInner();
  } catch (e) {
    // 執行期中斷（ReferenceError 等）直接寫 go.log，否則按鈕全癱時無從查起
    try { A("LogFrontend", "init failed: " + ((e && e.stack) || e)); } catch (_) {}
    toast(T("bootFail", {e: (e && e.message) || e}));
  }
}

async function initInner() {
  bindEvents();
  startHeightWatch();
  // 先等設定讀取並填好表單，之後才綁定自動存檔，
  // 避免表單空白階段的任何事件把空值寫回設定檔。
  try {
    const cfg = await getConfig();
    state.cfg = cfg || {};
  } catch (e) {
    toast(T("cfgLoadFail", {e: e.message}));
    state.cfg = state.cfg || {};
  }
  applyCfg(state.cfg);
  cfgLoaded = true;
  bindAutoSave();
  // 啟動時套用置頂設定：舊版只在設定頁切換按鈕視覺狀態，從未真正對視窗
  // 呼叫 SetAlwaysOnTop → 重開後「置頂」形同虛設（2026-12-16 事故）。
  if (state.cfg.AlwaysOnTop) A("SetAlwaysOnTop", true).catch(() => {});
  fitWindowHeight();
  listenClipboard();
  listenTrayEvents();
  listenCloseConfirm();
  bindCloseConfirm();
  startClipboardWatch();
  // JS 版本戳記：跟後端 [build] 戳記配對，一眼確認 WebView2 跑的是新版 JS
  //（快取舊 JS 時，後端 [build] 是新版、[frontend] 會缺或顯示舊版號）
  try { A("LogFrontend", "js-boot v=20261216b appendChild=" + (typeof renderHistory === "function")); } catch (_) {}
  // 設定頁最下方「版本」列：後端 GetVersion（AppVersion＋buildID）
  try { A("GetVersion").then(v => { if (v) $("#appVersion").textContent = v; }).catch(() => {}); } catch (_) {}
}

// 等 Wails binding 就緒再 init（Wails 注入 window.go 比 DOMContentLoaded 晚）
function boot() {
  if (findApp()) {
    init();
    return;
  }
  setTimeout(boot, 80);
}

// 介面語言：cfg.Language 決定 UI 字串語言（zh-TW/zh-CN/en/ja）。
// 切換時 i18nSetLang 重填 data-i18n 元素並更新 <html lang>。
function applyUiLanguage() {
  const lang = (state.cfg && state.cfg.Language) || "zh-TW";
  $("#cfgUiLanguage").value = I18N[lang] ? lang : "zh-TW";
  i18nSetLang($("#cfgUiLanguage").value);
}

function applyCfg(cfg) {
  cfg = cfg || {};
  state.cfg = cfg;
  // 舊設定檔若沒有此欄位，預設開啟自動翻譯
  state.autoTranslate = cfg.AutoTranslate !== false;
  cfg.AutoTranslate = state.autoTranslate;
  // UI 語言先套用（影響全介面文字），之後再填表單
  applyUiLanguage();
  // 語言列預設：來源 auto、目標跟介面語言（選項已於 applyI18n 填好）
  syncLangDefaults();
  $("#btnAuto").classList.toggle("active", state.autoTranslate);
  $("#btnTop").classList.toggle("active", cfg.AlwaysOnTop);
  $("#btnClip").classList.toggle("active", state.clipWatch);
  // 設定面板欄位
  $("#cfgAutoTranslate").checked = state.autoTranslate;
  $("#cfgTop").checked = cfg.AlwaysOnTop;
  $("#cfgClipWatch").checked = state.clipWatch;
  $("#cfgHistoryLimit").value = cfg.HistoryLimit || 200;
  $("#cfgRunAtStartup").checked = !!cfg.RunAtStartup;
  $("#cfgStartupMode").value = cfg.StartupMode || "window";
  $("#cfgHotkeyMain").value = cfg.HotkeyMain || "Alt+=";
  $("#cfgHotkeyShot").value = cfg.HotkeyShot || "Alt+-";
  $("#cfgCloseBehavior").value = cfg.CloseBehavior || "ask";
  $("#cfgMsKey").value = (cfg.Services && cfg.Services["microsoft"] && cfg.Services["microsoft"].Key) || "";
  $("#cfgMsEndpoint").value = (cfg.Services && cfg.Services["microsoft"] && cfg.Services["microsoft"].Endpoint) || "";
  $("#cfgMsRegion").value = (cfg.Services && cfg.Services["microsoft"] && cfg.Services["microsoft"].Region) || "";
  $("#cfgDeeplKey").value = (cfg.Services && cfg.Services["deepl"] && cfg.Services["deepl"].Key) || "";
  // 舊設定檔可能缺少這些區塊，用空物件避免例外中斷後面的 applyServiceRows()
  const ollama = cfg.Ollama || {};
  const llm = cfg.LLM || {};
  const tts = cfg.TTS || {};
  $("#cfgOllamaBase").value = ollama.BaseURL || "";
  $("#cfgOllamaModel").value = ollama.Model || "";
  $("#cfgOcrEngine").value = cfg.OcrEngine || "windows";
  $("#cfgLlmBase").value = llm.BaseURL || "";
  $("#cfgLlmKey").value = llm.APIKey || "";
  $("#cfgLlmModel").value = llm.Model || "";
  $("#cfgTtsEngine").value = tts.Engine || "sapi";
  $("#cfgTtsVoiceMode").value = tts.VoiceMode || "auto";
  $("#cfgTtsVoice").value = tts.Voice || "auto";
  $("#cfgTtsVoiceZh").value = tts.VoiceZh || "";
  $("#cfgTtsVoiceEn").value = tts.VoiceEn || "";
  $("#cfgTtsVoiceJa").value = tts.VoiceJa || "";
  $("#cfgTtsSpeed").value = tts.Speed || "1.15";
  $("#cfgTtsEdgeVoice").value = tts.EdgeVoice || "";
  $("#cfgTtsPlayer").value = tts.Player || "webview";
  // 依引擎顯示對應的語音設定列（SAPI 與 Edge 分開）
  updateTtsEngineRows();
  updateTtsVoiceRows();
  // 「顯示在介面的服務」勾選（Services[name].Enabled）
  $("#cfgSvcGoogle").checked = !!(cfg.Services && cfg.Services["google"] && cfg.Services["google"].Enabled);
  $("#cfgSvcCaiyun").checked = !!(cfg.Services && cfg.Services["caiyun"] && cfg.Services["caiyun"].Enabled);
  $("#cfgSvcKingsoft").checked = !!(cfg.Services && cfg.Services["kingsoft"] && cfg.Services["kingsoft"].Enabled);
  $("#cfgSvcMsedge").checked = !!(cfg.Services && cfg.Services["msedge"] && cfg.Services["msedge"].Enabled);
  $("#cfgSvcYandex").checked = !!(cfg.Services && cfg.Services["yandex"] && cfg.Services["yandex"].Enabled);
  $("#cfgSvcMicrosoft").checked = !!(cfg.Services && cfg.Services["microsoft"] && cfg.Services["microsoft"].Enabled);
  $("#cfgSvcDeepl").checked = !!(cfg.Services && cfg.Services["deepl"] && cfg.Services["deepl"].Enabled);
  $("#cfgSvcOllama").checked = !!(cfg.Services && cfg.Services["ollama"] && cfg.Services["ollama"].Enabled);
  $("#cfgSvcAi").checked = !!(cfg.Services && cfg.Services["ai"] && cfg.Services["ai"].Enabled);
  // 介面字型
  const fontSel = $("#cfgFontFamily");
  if (fontSel) fontSel.value = cfg.FontFamily || "";
  document.body.style.fontFamily = cfg.FontFamily || "";
  // 介面放大
  $("#cfgUiZoom").value = String(cfg.Zoom || 1);
  applyZoom(cfg.Zoom || 1);
  // 服務列的在地模型下拉同步為設定檔已選模型，不必再次選擇
  const ollamaSel = $("#ollamaModel");
  if (ollamaSel && cfg.Ollama && cfg.Ollama.Model) ollamaSel.value = cfg.Ollama.Model;
  applyServiceRows();
}

// 朗讀語音模式切換顯示/隱藏對應列。
// 注意：必須定義在頂層 —— applyCfg（啟動回填）會呼叫它；
// 若只在 bindEvents 內定義，applyCfg 會拋 ReferenceError，
// 導致整條回填（服務勾選、字型、服務列）與 cfgLoaded/bindAutoSave 全中斷，
// 「儲存」按鈕因此變成假動作（autoSave 被 cfgLoaded 擋掉）。
function updateTtsVoiceRows() {
  const mode = $("#cfgTtsVoiceMode").value;
  const fixedRow = $("#ttsFixedVoiceRow");
  const perLangRows = [
    $("#ttsPerLangVoiceRow"),
    $("#ttsPerLangVoiceRowEn"),
    $("#ttsPerLangVoiceRowJa")
  ];
  if (mode === "fixed") {
    fixedRow.style.display = "";
    perLangRows.forEach(r => r.style.display = "none");
  } else if (mode === "per_lang") {
    fixedRow.style.display = "none";
    perLangRows.forEach(r => r.style.display = "");
  } else { // auto
    fixedRow.style.display = "none";
    perLangRows.forEach(r => r.style.display = "none");
  }
}

// 依引擎（SAPI / Edge）顯示對應的語音設定列：SAPI 用 voice_mode + SAPI 語音列，
// Edge 用 EdgeVoice + 播放器列；兩套互相獨立，切換引擎不影響對方已存的值。
function updateTtsEngineRows() {
  const engine = $("#cfgTtsEngine").value;
  const sapiSection = $("#ttsSapiRows");
  const edgeRows = [$("#ttsEdgeVoiceRow"), $("#ttsPlayerRow")];
  if (sapiSection) sapiSection.style.display = engine === "sapi" ? "" : "none";
  edgeRows.forEach(r => { if (r) r.style.display = engine === "edge" ? "" : "none"; });
}

// Edge 語音下拉：依目標語言列出 Edge 神經語音，還原已存 EdgeVoice。
async function listEdgeVoices() {
  const sel = $("#cfgTtsEdgeVoice");
  const btn = $("#btnListEdgeVoices");
  if (!sel) return;
  if (btn) {
    btn.disabled = true;
    btn.textContent = T("listVoicesBusy");
  }
  const lang = $("#targetLang").value || "zh-Hant";
  let opts = [];
  try {
    opts = await A("TTSVoiceOptions", lang);
  } catch (e) { /* 列語音失敗不阻斷 */ }
  const saved = (state.cfg && state.cfg.TTS && state.cfg.TTS.EdgeVoice) || "";
  sel.innerHTML = '<option value="">' + T("autoPick") + '</option>';
  (opts || []).forEach(v => {
    const o = document.createElement("option");
    o.value = v.id; o.textContent = v.label;
    sel.appendChild(o);
  });
  if (saved) {
    if (!sel.querySelector('option[value="' + saved + '"]')) {
      const o = document.createElement("option");
      o.value = saved; o.textContent = saved;
      sel.appendChild(o);
    }
    sel.value = saved;
  }
  if (btn) {
    btn.disabled = false;
    btn.textContent = T("listVoices");
  }
}

function bindEvents() {
  // 置頂
  $("#btnTop").addEventListener("click", async () => {
    const on = !$("#btnTop").classList.contains("active");
    $("#btnTop").classList.toggle("active", on);
    await A("SetAlwaysOnTop", on);
  });

  // 剪貼板監聽
  $("#btnClip").addEventListener("click", () => {
    state.clipWatch = !state.clipWatch;
    $("#btnClip").classList.toggle("active", state.clipWatch);
    A("StartClipboardWatch", state.clipWatch);
  });

  // 剪貼板一鍵翻譯（讀目前剪貼板）
  $("#btnClip").addEventListener("dblclick", async () => {
    try {
      const text = await A("GetClipboardText");
      if (text) {
        $("#sourceText").value = text;
        onSourceChange();
      }
    } catch (e) { toast(T("clipReadFail", {e: e.message})); }
  });

  // 切换翻譯模式時，同時開啟自動翻譯並同步状态/設定面板勾選
  function enableAutoTranslate() {
    state.autoTranslate = true;
    $("#cfgAutoTranslate").checked = true;
  }

  // 自動翻譯（免費引擎）
  $("#btnAuto").addEventListener("click", async () => {
    state.service = "auto";
    $("#btnAuto").classList.add("active");
    $("#serviceLabel").textContent = svcDisplayName("auto");
    enableAutoTranslate();
    const cfg = await getConfig();
    cfg.AutoTranslate = true;
    state.cfg = cfg;
    await A("SaveConfig", JSON.stringify(toWireConfig(cfg)));
    onSourceChange();
  });

  // 文本變式：選取畫面文字 → 填入來源框
  $("#btnVariant").addEventListener("click", () => {
    const sel = window.getSelection();
    const t = sel ? sel.toString() : "";
    if (t) {
      $("#sourceText").value = t;
      onSourceChange();
    } else {
      toast(T("selectTextFirst"));
    }
  });

  // 圖片導入 → OCR
  $("#btnImgOcr").addEventListener("click", () => $("#ocrFile").click());
  $("#ocrFile").addEventListener("change", onOcrFile);

  // 截圖 → APP 內建全屏選區 → 拖框取一段文字 → OCR 進輸入框
  $("#btnScreenshot").addEventListener("click", async () => {
    // 立刻設 shotActive：BeginScreenShot 要 >250ms 放大視窗，這段空檔裡
    // 看門狗若鑽進來會把全屏視窗縮回內容高度（選區變小方塊）。
    // Go 端 FitWindowHeight 也有 lastShot guard，雙保險。
    shotActive = true;
    try {
      const shot = await A("BeginScreenShot");
      openShotSelect(shot);
    } catch (e) {
      shotActive = false;
      toast(T("shotFail", {e: (e && e.message) || String(e)}));
    }
  });

  // 清空輸入框
  $("#btnClearInput").addEventListener("click", () => {
    const src = $("#sourceText");
    src.value = "";
    src.focus();
    onSourceChange();
  });

  // 停止朗讀
  $("#btnStop").addEventListener("click", () => stopSpeaking());

  // 朗讀：播放中再按一次即停止
  $("#btnSpeak").addEventListener("click", () => {
    if (speaking) stopSpeaking();
    else doSpeak();
  });

  // 歷史面板
  $("#btnHistory").addEventListener("click", openHistory);
  $("#btnCloseHistory").addEventListener("click", () => $("#historyPanel").style.display = "none");
  // 清空全部歷史
  $("#btnClearAllHistory").addEventListener("click", async () => {
    const n = state.hist ? state.hist.length : 0;
    if (!n) { toast(T("noHistToClear")); return; }
    await A("ClearHistory");
    state.hist = [];
    renderHistory(state.hist);
    toast(T("clearedHist", {n: n}));
  });

  // 服務快速選取
  $("#btnService").addEventListener("click", cycleService);
  $("#btnSetting").addEventListener("click", openSetting);

  // 切換來源/目標
  $("#btnSwap").addEventListener("click", () => {
    const s = $("#sourceLang").value;
    const t = $("#targetLang").value;
    if (s === "auto") return;
    $("#sourceLang").value = t;
    $("#targetLang").value = s;
  });

  // 來源框
  $("#sourceText").addEventListener("input", onSourceChange);
  $("#btnTranslate").addEventListener("click", doTranslate);
  $("#btnCopy").addEventListener("click", async () => {
    const t = $("#sourceText").value;
    if (t) await A("SetClipboardText", t);
  });
  $("#btnNoLine").addEventListener("click", () => {
    $("#sourceText").value = $("#sourceText").value.replace(/\s*\n\s*/g, "");
    onSourceChange();
  });
  $("#btnNoSpace").addEventListener("click", () => {
    $("#sourceText").value = $("#sourceText").value.replace(/\s+/g, " ").trim();
    onSourceChange();
  });

  // 朗讀
  $("#btnSpeak").addEventListener("click", () => doSpeak());

  // 設定面板
  $("#btnCloseSetting").addEventListener("click", closeSettingPanel);
  $("#btnSaveSetting").addEventListener("click", saveSetting);
  $("#btnResetSetting").addEventListener("click", async () => {
    await A("ResetConfig");
    toast(T("resetDone"));
    const cfg = await getConfig();
    state.cfg = cfg;
    applyCfg(cfg);
  });
  // 從上一份備份還原（避免誤改/清空後找不回）
  $("#btnRestoreSetting").addEventListener("click", async () => {
    try {
      await A("RestoreConfig");
      const cfg = await getConfig();
      state.cfg = cfg;
      applyCfg(cfg);
      toast(T("restoreDone"));
    } catch (e) {
      toast(T("restoreFail", {e: e.message}));
    }
  });
  $("#btnClearHistory").addEventListener("click", async () => {
    await A("ClearHistory");
    toast(T("histCleared"));
  });

  // 服務列點擊 → 展開詳情
  $$(".svc").forEach(el => {
    el.addEventListener("click", (e) => {
      if (e.target.classList.contains("svc-model") || e.target.closest(".svc-detail")) return;
      const detail = el.querySelector(".svc-detail");
      if (detail) {
        const open = detail.style.display === "none";
        detail.style.display = open ? "block" : "none";
        el.classList.toggle("open", open);
        fitWindowHeight();
      }
    });
  });

  // 各結果欄的朗讀／複製 icon：事件委派，確保按鈕一律可點擊
  document.addEventListener("click", async (e) => {
    const btn = e.target.closest && e.target.closest(".detail-btn");
    if (!btn || btn.disabled) return;
    e.stopPropagation();
    const detail = btn.closest(".svc-detail");
    const textEl = detail && detail.querySelector(".detail-text");
    const text = textEl ? textEl.textContent.trim() : "";
    if (!text) return;
    if (btn.classList.contains("detail-speak")) {
      await speakText(text, $("#targetLang").value);
    } else if (btn.classList.contains("detail-copy")) {
      try {
        await A("SetClipboardText", text);
      } catch (err) {
        toast(T("copyFail", {e: (err && err.message) || err}));
      }
    }
  });

  // Ollama 模型下拉（服務列）
  A("ListOllamaModels").then(models => {
    const sel = $("#ollamaModel");
    sel.innerHTML = "<option value=''>" + T("pickModel") + "</option>";
    (models || []).forEach(m => {
      const o = document.createElement("option");
      o.value = m; o.textContent = m;
      sel.appendChild(o);
    });
    // 同步設定檔已選的在地模型
    if (state.cfg && state.cfg.Ollama && state.cfg.Ollama.Model) sel.value = state.cfg.Ollama.Model;
  }).catch(() => {});

  // 服務列若改了在地模型，寫回設定檔（翻譯直接使用，不需再到設定頁改）
  $("#ollamaModel").addEventListener("change", (e) => {
    if (!state.cfg) state.cfg = {};
    if (!state.cfg.Ollama) state.cfg.Ollama = {};
    state.cfg.Ollama.Model = e.target.value;
    A("SaveConfig", JSON.stringify(toWireConfig(state.cfg))).catch(() => {});
  });

  // 設定頁：搜尋 AI（OpenAI 相容）模型並選擇
  $("#btnListAiModels").addEventListener("click", async () => {
    const btn = $("#btnListAiModels");
    const sel = $("#cfgLlmModelPick");
    btn.disabled = true;
    btn.textContent = T("searching");
    try {
      const models = await A("ListAIModels", $("#cfgLlmBase").value, $("#cfgLlmKey").value);
      sel.innerHTML = '<option value="">' + T("modelPickPh") + '</option>';
      (models || []).forEach(m => {
        const o = document.createElement("option");
        o.value = m; o.textContent = m;
        sel.appendChild(o);
      });
      sel.style.display = models && models.length ? "block" : "none";
      toast(models && models.length ? T("foundModels", {n: models.length}) : T("noModels"));
    } catch (e) {
      toast(T("searchFail", {e: (e && e.message) || e || T("errUnknown")}));
    } finally {
      btn.disabled = false;
      btn.textContent = T("modelSearch");
    }
  });
  $("#cfgLlmModelPick").addEventListener("change", (e) => {
    if (e.target.value) { $("#cfgLlmModel").value = e.target.value; autoSave(); }
  });

  // 設定頁：搜尋在地 Ollama 模型並選擇
  $("#btnListOllamaModels").addEventListener("click", async () => {
    const btn = $("#btnListOllamaModels");
    const sel = $("#cfgOllamaModelPick");
    btn.disabled = true;
    btn.textContent = T("searching");
    try {
      const models = await A("ListOllamaModelsFor", $("#cfgOllamaBase").value);
      sel.innerHTML = '<option value="">' + T("modelPickPh") + '</option>';
      (models || []).forEach(m => {
        const o = document.createElement("option");
        o.value = m; o.textContent = m;
        sel.appendChild(o);
      });
      sel.style.display = models && models.length ? "block" : "none";
      toast(models && models.length ? T("foundLocalModels", {n: models.length}) : T("noLocalModels"));
    } catch (e) {
      toast(T("searchFail", {e: (e && e.message) || e || T("errUnknown")}));
    } finally {
      btn.disabled = false;
      btn.textContent = T("modelSearch");
    }
  });
  $("#cfgOllamaModelPick").addEventListener("change", (e) => {
    if (e.target.value) { $("#cfgOllamaModel").value = e.target.value; autoSave(); }
  });

  // RapidOCR：下載引擎與模型（~48MB），下載完即可離線使用
  $("#btnDownloadRapid").addEventListener("click", async () => {
    const btn = $("#btnDownloadRapid");
    const st = $("#rapidStatus");
    const say = (m) => { if (st) st.textContent = m; };
    btn.disabled = true;
    say(T("dling"));
    try {
      await A("RapidOCRDownload");
      say(T("done"));
      toast(T("rapidOk"));
    } catch (e) {
      say(T("dlFailed"));
      toast(T("rapidFail", {e: (e && e.message) || e}));
    } finally {
      btn.disabled = false;
    }
  });
  // 開設定頁時顯示 RapidOCR 狀態
  A("RapidAvailable").then((ok) => {
    const st = $("#rapidStatus");
    if (st) { st.dataset.i18nStatus = ok ? "installed" : "notDownloaded"; st.textContent = T(st.dataset.i18nStatus); }
  }).catch(() => {});

  // 設定頁：列出 SAPI 朗讀角色（含 online 與在地自然語音）並選擇
  $("#btnListTtsVoices").addEventListener("click", () => listTtsVoices("#cfgTtsVoice"));
  $("#btnListTtsVoicesZh").addEventListener("click", () => listTtsVoices("#cfgTtsVoiceZh"));
  $("#btnListTtsVoicesEn").addEventListener("click", () => listTtsVoices("#cfgTtsVoiceEn"));
  $("#btnListTtsVoicesJa").addEventListener("click", () => listTtsVoices("#cfgTtsVoiceJa"));
  $("#btnListEdgeVoices").addEventListener("click", () => listEdgeVoices());
  // SAPI 提示：NaturalVoiceSAPIAdapter 專案頁
  $("#lnkSapiAdapter").addEventListener("click", (e) => {
    e.preventDefault();
    A("OpenExternal", "https://github.com/gexgd0419/NaturalVoiceSAPIAdapter").catch(() => {});
  });
  // 引擎切換：SAPI 與 Edge 各顯示自己的語音列，且互不覆蓋已存值
  $("#cfgTtsEngine").addEventListener("change", (e) => {
    updateTtsEngineRows();
    if (e.target.value === "edge") listEdgeVoices();
    autoSave();
  });
  $("#cfgTtsVoice").addEventListener("change", (e) => {
    if (!state.cfg) state.cfg = {};
    if (!state.cfg.TTS) state.cfg.TTS = {};
    state.cfg.TTS.Voice = e.target.value || "auto";
    autoSave();
  });
  $("#cfgTtsVoiceZh").addEventListener("change", (e) => {
    if (!state.cfg) state.cfg = {};
    if (!state.cfg.TTS) state.cfg.TTS = {};
    state.cfg.TTS.VoiceZh = e.target.value || "";
    autoSave();
  });
  $("#cfgTtsVoiceEn").addEventListener("change", (e) => {
    if (!state.cfg) state.cfg = {};
    if (!state.cfg.TTS) state.cfg.TTS = {};
    state.cfg.TTS.VoiceEn = e.target.value || "";
    autoSave();
  });
  $("#cfgTtsVoiceJa").addEventListener("change", (e) => {
    if (!state.cfg) state.cfg = {};
    if (!state.cfg.TTS) state.cfg.TTS = {};
    state.cfg.TTS.VoiceJa = e.target.value || "";
    autoSave();
  });
  $("#cfgTtsVoiceMode").addEventListener("change", () => {
    updateTtsVoiceRows();
    if (!state.cfg) state.cfg = {};
    if (!state.cfg.TTS) state.cfg.TTS = {};
    state.cfg.TTS.VoiceMode = $("#cfgTtsVoiceMode").value;
    autoSave();
  });

  // 設定頁：列出系統字型並選擇
  $("#btnListFonts").addEventListener("click", async () => {
    const btn = $("#btnListFonts");
    const sel = $("#cfgFontFamily");
    btn.disabled = true;
    btn.textContent = T("listFontsBusy");
    try {
      const fonts = await A("ListFonts");
      sel.innerHTML = '<option value="">' + T("sysDefault") + '</option>';
      (fonts || []).forEach(f => {
        const o = document.createElement("option");
        o.value = f; o.textContent = f;
        sel.appendChild(o);
      });
      sel.style.display = fonts && fonts.length ? "block" : "none";
      toast(fonts && fonts.length ? T("foundFonts", {n: fonts.length}) : T("noFonts"));
    } catch (e) {
      toast(T("listFontsFail", {e: (e && e.message) || e || T("errUnknown")}));
    } finally {
      btn.disabled = false;
      btn.textContent = T("listFonts");
    }
  });
  $("#cfgFontFamily").addEventListener("change", (e) => {
    if (!state.cfg) state.cfg = {};
    state.cfg.FontFamily = e.target.value;
    document.body.style.fontFamily = e.target.value || "";
    autoSave();
  });

  // 設定頁「顯示在介面的服務」勾選 → 同步到 Services[name].Enabled
  $$(".svcPick").forEach(el => {
    el.addEventListener("change", () => {
      const map = {
        cfgSvcGoogle: "google", cfgSvcCaiyun: "caiyun", cfgSvcKingsoft: "kingsoft",
        cfgSvcMsedge: "msedge", cfgSvcYandex: "yandex",
        cfgSvcMicrosoft: "microsoft", cfgSvcDeepl: "deepl", cfgSvcOllama: "ollama", cfgSvcAi: "ai",
      };
      const name = map[el.id];
      if (name) {
        state.cfg.Services[name] = { ...(state.cfg.Services[name] || {}), Enabled: el.checked };
        // 設定頁勾選：只更新服務列顯示，不觸發視窗高度重算
        applyServiceRows();
        A("SaveConfig", JSON.stringify(toWireConfig(state.cfg))).catch(() => {});
      }
    });
  });
}

// 依「設定頁勾選顯示」的 Services[name].Enabled，決定服務列哪些行顯示。
// 對照 HTML 全部 7 行：被勾選的顯示、其餘一律隱藏（用 class 而非 inline style，
// 避免被 CSS 覆寫）。未勾選的服務不顯示也不請求 — 不預設補 Google/彩雲。
function applyServiceRows() {
  const allNames = ["google", "caiyun", "kingsoft", "msedge", "yandex", "microsoft", "deepl", "ollama", "ai"];
  const visible = allNames.filter(n => state.cfg && state.cfg.Services && state.cfg.Services[n] && state.cfg.Services[n].Enabled);
  const set = new Set(visible);
  allNames.forEach(n => {
    const el = document.querySelector(`.svc[data-svc="${n}"]`);
    if (el) el.classList.toggle("hidden", !set.has(n));
  });
  // 設定頁勾選時不自動重算視窗高度，由使用者關閉設定或主畫面互動時再計算
}

function listenClipboard() {
  // 後端 timer 偵測到剪貼板變化時 EventsEmit("gt:clipboard")。
  // Wails v2 的 runtime 掛在 window.runtime（由 Wails 執行時注入），
  // 方法為 window.runtime.EventsOn(event, callback)。
  const rt = window.runtime || (window.wails && window.wails.runtime);
  if (rt && rt.EventsOn) {
    rt.EventsOn("gt:clipboard", function (text) {
      $("#sourceText").value = text;
      onSourceChange();
    });
  }
}

// 托盤選單 event（Go 端 tray.go 發出）：
//   - gt:tray-screenshot：BeginScreenShot 完成，掛內建截圖選區 UI（同相機鍵流程）
function listenTrayEvents() {
  const rt = window.runtime || (window.wails && window.wails.runtime);
  if (!rt || !rt.EventsOn) return;
  rt.EventsOn("gt:tray-screenshot", function (shot) {
    shotActive = true;
    openShotSelect(shot);
  });
}

// 關閉確認對話框：Go OnBeforeClose 攔 X 後發 gt:close-confirm，
// 顯示三選一（完全離開／隱藏到系統匣／最小化）＋「記住不再提示」。
function listenCloseConfirm() {
  const rt = window.runtime || (window.wails && window.wails.runtime);
  if (!rt || !rt.EventsOn) return;
  rt.EventsOn("gt:close-confirm", function () {
    showCloseConfirm();
  });
}

function showCloseConfirm() {
  const dlg = $("#closeConfirm");
  if (!dlg) return;
  $("#closeRemember").checked = false;
  dlg.style.display = "flex";
}

function bindCloseConfirm() {
  const pick = (action) => {
    const remember = $("#closeRemember").checked;
    $("#closeConfirm").style.display = "none";
    A("CloseDecision", action, remember).catch((e) => toast(T("closeActFail", {e: (e && e.message) || e})));
  };
  $("#closeOptExit").addEventListener("click", () => pick("exit"));
  $("#closeOptTray").addEventListener("click", () => pick("tray"));
  $("#closeOptMin").addEventListener("click", () => pick("minimize"));
  $("#closeCancel").addEventListener("click", () => {
    $("#closeConfirm").style.display = "none";
    A("CloseCancel").catch(() => {});
  });
}

function startClipboardWatch() {
  A("StartClipboardWatch", state.clipWatch).catch(() => {});
}

async function openHistory() {
  const list = await A("GetHistory");
  state.hist = (list || []).slice().reverse();
  state.histIndex = 0;
  renderHistory(state.hist);
  $("#historyPanel").style.display = "flex";
}

function openSetting() {
  $("#settingPanel").style.display = "flex";
  // 開啟設定頁時預先列出對應引擎的朗讀角色，讓已選角色能正確顯示
  if ($("#cfgTtsEngine").value === "edge") listEdgeVoices();
  else listTtsVoices();
}

// 列出 SAPI 朗讀角色填入下拉；開設定頁與點「列語音」都會呼叫。
async function listTtsVoices(selector) {
  if (!selector) selector = "#cfgTtsVoice";
  const btnMap = {
    "#cfgTtsVoice": "#btnListTtsVoices",
    "#cfgTtsVoiceZh": "#btnListTtsVoicesZh",
    "#cfgTtsVoiceEn": "#btnListTtsVoicesEn",
    "#cfgTtsVoiceJa": "#btnListTtsVoicesJa",
  };
  const btn = $(btnMap[selector] || "#btnListTtsVoices");
  const sel = $(selector);
  if (!sel) return;
  if (btn) {
    btn.disabled = true;
    btn.textContent = T("listVoicesBusy");
  }
  let voices = [];
  try {
    voices = await A("SapiVoices");
  } catch (e) {
    // SAPI 列語音失敗不阻斷
  }
  const voiceKeyMap = {
    "#cfgTtsVoice": "Voice",
    "#cfgTtsVoiceZh": "VoiceZh",
    "#cfgTtsVoiceEn": "VoiceEn",
    "#cfgTtsVoiceJa": "VoiceJa",
  };
  const saved = state.cfg && state.cfg.TTS && state.cfg.TTS[voiceKeyMap[selector] || "Voice"];
  sel.innerHTML = '<option value="">' + T("autoPick") + '</option>';
  if (selector === "#cfgTtsVoice") {
    // 主語音選單保留 auto 選項
    sel.innerHTML = '<option value="auto">' + T("sysDefault") + '</option>';
  }
  (voices || []).forEach(v => {
    const o = document.createElement("option");
    o.value = v.id;
    o.textContent = v.label;
    sel.appendChild(o);
  });
  // 還原已存的角色；若清單沒有該值則新增一項以免選單空白
  if (saved && saved !== "auto") {
    if (!sel.querySelector('option[value="' + saved + '"]')) {
      const o = document.createElement("option");
      o.value = saved;
      o.textContent = saved;
      sel.appendChild(o);
    }
    sel.value = saved;
  }
  if (btn) {
    btn.disabled = false;
    btn.textContent = T("listVoices");
  }
}

function collectCfgFromForm() {
  // 只保留 PascalCase 欄位：state.cfg 可能同時含 snake_case（後端 JSON tag），
  // 若一起序列化，Go 反序列化時大小寫欄位互相覆蓋，會讓 URL/Key 遺失。
  const base = state.cfg || {};
  const cfg = {
    Language: $("#cfgUiLanguage").value || base.Language || "zh-TW",
    AutoTranslate: base.AutoTranslate,
    SourceLang: $("#sourceLang").value || base.SourceLang || "auto",
    TargetLang: $("#targetLang").value || base.TargetLang || "zh-Hant",
    AlwaysOnTop: base.AlwaysOnTop,
    FontFamily: base.FontFamily || "",
    Zoom: $("#cfgUiZoom") ? parseFloat($("#cfgUiZoom").value) : (base.Zoom || 1),
    HistoryLimit: base.HistoryLimit || 200,
    Services: base.Services || {},
    Ollama: base.Ollama || {},
    LLM: base.LLM || {},
    TTS: base.TTS || {},
  };
  cfg.AutoTranslate = $("#cfgAutoTranslate").checked;
  cfg.AlwaysOnTop = $("#cfgTop").checked;
  state.clipWatch = $("#cfgClipWatch").checked;
  cfg.HistoryLimit = parseInt($("#cfgHistoryLimit").value) || 200;
  if (!cfg.Services) cfg.Services = {};
  // 勾選顯示在介面的服務（Services[name].Enabled）
  const picks = {
    cfgSvcGoogle: "google", cfgSvcCaiyun: "caiyun", cfgSvcKingsoft: "kingsoft",
    cfgSvcMsedge: "msedge", cfgSvcYandex: "yandex",
    cfgSvcMicrosoft: "microsoft", cfgSvcDeepl: "deepl", cfgSvcOllama: "ollama", cfgSvcAi: "ai",
  };
  for (const [id, name] of Object.entries(picks)) {
    const el = document.getElementById(id);
    if (!el) continue;
    cfg.Services[name] = { ...(cfg.Services[name] || {}), Enabled: el.checked };
  }
  // 表單空值不覆蓋已存設定，避免意外清空 API key / 模型等
  const ms = (cfg.Services && cfg.Services["microsoft"]) || {};
  cfg.Services["microsoft"] = {
    ...ms,
    Key: $("#cfgMsKey").value || ms.Key || "",
    Endpoint: $("#cfgMsEndpoint").value || ms.Endpoint || "",
    Region: $("#cfgMsRegion").value || ms.Region || "",
  };
  const deepl = (cfg.Services && cfg.Services["deepl"]) || {};
  cfg.Services["deepl"] = { ...deepl, Key: $("#cfgDeeplKey").value || deepl.Key || "" };
  const ollama = cfg.Ollama || {};
  cfg.Ollama = {
    ...ollama,
    BaseURL: $("#cfgOllamaBase").value || ollama.BaseURL || "",
    Model: $("#cfgOllamaModel").value || ollama.Model || "",
  };
  // OCR 引擎：windows（內建）/ rapid（RapidOCR，需先下載模型）
  cfg.OcrEngine = $("#cfgOcrEngine").value || cfg.OcrEngine || "windows";
  // 啟動與快捷鍵
  cfg.RunAtStartup = $("#cfgRunAtStartup").checked;
  cfg.StartupMode = $("#cfgStartupMode").value || "window";
  cfg.HotkeyMain = $("#cfgHotkeyMain").value.trim() || "Alt+=";
  cfg.HotkeyShot = $("#cfgHotkeyShot").value.trim() || "Alt+-";
  cfg.CloseBehavior = $("#cfgCloseBehavior").value || "ask";
  const llm = cfg.LLM || {};
  cfg.LLM = {
    ...llm,
    BaseURL: $("#cfgLlmBase").value || llm.BaseURL || "",
    APIKey: $("#cfgLlmKey").value || llm.APIKey || "",
    Model: $("#cfgLlmModel").value || llm.Model || "",
  };
  const tts = cfg.TTS || {};
  cfg.TTS = {
    ...tts,
    Engine: $("#cfgTtsEngine").value || tts.Engine || "sapi",
    VoiceMode: $("#cfgTtsVoiceMode").value || tts.VoiceMode || "auto",
    Voice: $("#cfgTtsVoice").value || tts.Voice || "auto",
    VoiceZh: $("#cfgTtsVoiceZh").value || tts.VoiceZh || "",
    VoiceEn: $("#cfgTtsVoiceEn").value || tts.VoiceEn || "",
    VoiceJa: $("#cfgTtsVoiceJa").value || tts.VoiceJa || "",
    EdgeVoice: $("#cfgTtsEdgeVoice").value || tts.EdgeVoice || "",
    Player: $("#cfgTtsPlayer").value || tts.Player || "webview",
    Speed: $("#cfgTtsSpeed").value || tts.Speed || "1.15",
  };
  return cfg;
}

// 即改即存：設定頁任一欄位一變，就自動存檔。
function bindAutoSave() {
  const ids = [
    "cfgAutoTranslate", "cfgTop", "cfgClipWatch",
    "cfgHistoryLimit", "cfgMsKey", "cfgMsEndpoint", "cfgMsRegion",
    "cfgDeeplKey", "cfgOllamaBase", "cfgOllamaModel",
    "cfgLlmBase", "cfgLlmKey", "cfgLlmModel", "cfgOcrEngine",
    "cfgRunAtStartup", "cfgStartupMode", "cfgHotkeyMain", "cfgHotkeyShot",
    "cfgTtsEngine", "cfgTtsVoiceMode", "cfgTtsVoice", "cfgTtsVoiceZh", "cfgTtsVoiceEn", "cfgTtsVoiceJa", "cfgTtsEdgeVoice", "cfgTtsPlayer", "cfgTtsSpeed",
    "cfgUiLanguage",
    "cfgUiZoom",
  ];
  ids.forEach(id => {
    const el = document.getElementById(id);
    if (!el) return;
    el.addEventListener("change", () => autoSave());
    if (el.tagName === "INPUT" && (el.type === "text" || el.type === "password")) el.addEventListener("input", debounce(autoSave, 600));
  });
  // 置頂：設定頁勾選要「即時」對視窗生效（autoSave 只存檔），並同步工具列按鈕視覺
  $("#cfgTop").addEventListener("change", (e) => {
    A("SetAlwaysOnTop", e.target.checked).catch(() => {});
    $("#btnTop").classList.toggle("active", e.target.checked);
  });
  // 介面語言：選單一變立即套用全介面（再存檔由 autoSave 處理）
  $("#cfgUiLanguage").addEventListener("change", (e) => {
    i18nSetLang(e.target.value);
    syncLangDefaults();
    fitWindowHeight();
  });
  // 介面放大：選單一變立即 zoom 整頁（存檔由 autoSave 處理）
  $("#cfgUiZoom").addEventListener("change", (e) => {
    applyZoom(e.target.value);
  });
}

// 轉成後端 JSON tag（snake_case）格式。Go 的 encoding/json 對有 tag 的欄位
// 不接受 PascalCase 比對，直接傳 BaseURL/APIKey 會被丟棄（Model 例外）。
function toWireConfig(cfg) {
  const o = cfg.Ollama || {};
  const l = cfg.LLM || {};
  const t = cfg.TTS || {};
  const wire = {
    language: cfg.Language || "zh-TW",
    font_family: cfg.FontFamily || "",
    ui_zoom: cfg.Zoom || 1,
    auto_translate: !!cfg.AutoTranslate,
    source_lang: cfg.SourceLang || "",
    target_lang: cfg.TargetLang || "zh-Hant",
    always_on_top: !!cfg.AlwaysOnTop,
    history_limit: cfg.HistoryLimit || 200,
    run_at_startup: !!cfg.RunAtStartup,
    startup_mode: cfg.StartupMode || "window",
    hotkey_main: cfg.HotkeyMain || "Alt+=",
    hotkey_shot: cfg.HotkeyShot || "Alt+-",
    close_behavior: cfg.CloseBehavior || "ask",
    services: {},
    ollama: { base_url: o.BaseURL || "", model: o.Model || "" },
    ocr_engine: cfg.OcrEngine || "windows",
    llm: { base_url: l.BaseURL || "", api_key: l.APIKey || "", model: l.Model || "" },
    tts: {
      engine: t.Engine || "sapi",
      voice_mode: t.VoiceMode || "auto",
      voice: t.Voice || "auto",
      voice_zh: t.VoiceZh || "",
      voice_en: t.VoiceEn || "",
      voice_ja: t.VoiceJa || "",
      edge_voice: t.EdgeVoice || "",
      player: t.Player || "webview",
      speed: t.Speed || "1.15"
    },
  };
  for (const [name, s] of Object.entries(cfg.Services || {})) {
    wire.services[name] = {
      enabled: !!s.Enabled,
      key: s.Key || "",
      endpoint: s.Endpoint || "",
      region: s.Region || "",
    };
  }
  return wire;
}

async function autoSave() {
  // 設定尚未載入完成前不存檔，避免空表單覆蓋已存設定
  if (!cfgLoaded) return;
  const cfg = collectCfgFromForm();
  try {
    await A("SaveConfig", JSON.stringify(toWireConfig(cfg)));
    state.cfg = cfg;
    // 立即回讀驗證，確保 URL / Key 真的寫進設定檔
    const saved = await getConfig();
    if ((cfg.LLM.APIKey || "") !== (saved.LLM.APIKey || "") ||
        (cfg.LLM.BaseURL || "") !== (saved.LLM.BaseURL || "")) {
      toast(T("aiSaveWarn"));
    }
    A("StartClipboardWatch", state.clipWatch).catch(() => {});
  } catch (e) {
    toast(T("saveFail", {e: e.message}));
  }
}

// 設定頁關閉：先隱藏，再重算視窗高度 — 關掉服務列後內容變矮，
// 要把視窗縮回、清掉 svc-scroll 鎖定（inline 高度/class），不留下方空白。
// 設定頁開啟時 fit 有 guard 不重算（防下拉彈回），故必須在關閉補算一次。
function closeSettingPanel() {
  $("#settingPanel").style.display = "none";
  fitWindowHeightNow();
}

async function saveSetting() {
  await autoSave();
  toast(T("saved"));
  closeSettingPanel();
}

// 把後端錯誤訊息縮成一行原因顯示在結果欄：認出 HTTP 狀態碼給中文短名，
// 其餘截前 60 字，避免把長 HTML/JSON 回應印進介面。
function shortErr(msg) {
  const m = String(msg || "").match(/(回傳|HTTP)\s*(\d{3})/i);
  const code = m ? m[2] : "";
  if (code === "400") return T("err400");
  if (code === "401") return T("err401");
  if (code === "403") return T("err403");
  if (code === "404") return T("err404");
  if (code === "429") return T("err429");
  if (code >= "500" && code <= "599") return T("err5xx", {code: code});
  if (code) return "HTTP " + code;
  const s = String(msg || T("errUnknown")).replace(/\s+/g, " ").trim();
  if (/超時|timeout|deadline/i.test(s)) return T("errTimeout");
  if (/連線|dial|connect|network|no such host/i.test(s)) return T("errNet");
  if (/JSON/i.test(s)) return T("errJson");
  return s ? (s.length > 60 ? s.slice(0, 60) + "…" : s) : T("errUnknown");
}

async function detectSourceLang(text) {
  // 本地偵測語言（Go 端 DetectLang：假名/漢字/西文統計），零網路請求。
  // 不借道 Google — 未勾選的服務不準發請求。
  const code = await A("DetectLang", text);
  if (code) {
    const btn = $("#btnDetect");
    btn.textContent = i18nLangName(code);
    btn.dataset.detected = "true";
    btn.disabled = true;
    btn.classList.add("detecting");
  }
}

function resetDetectButton() {
  const btn = $("#btnDetect");
  btn.innerHTML = "<span>" + T("detect") + "</span>";
  btn.dataset.detected = "false";
  btn.disabled = false;
  btn.classList.remove("detecting");
}

async function onSourceChange() {
  const text = $("#sourceText").value.trim();
  clearTimeout(detectTimer);
  if (text) {
    detectTimer = setTimeout(async () => {
      const currentText = $("#sourceText").value.trim();
      if (currentText === text) {
        await detectSourceLang(currentText);
      }
    }, 400);
  } else {
    resetDetectButton();
  }
  if (state.autoTranslate) debounce(translateNow);
}

function debounce(fn, wait = 400) {
  clearTimeout(fn._t);
  fn._t = setTimeout(fn, wait);
}

async function doTranslate() { await translateNow(); }

// 金山詞霸單詞卡片（照截圖：單詞 + 英美發音 + 詞性釋義 + 變位）。
// 僅在來源語言設「auto」且輸入是單詞時顯示；手動選了來源語言則照常翻譯。
function esc(s) {
  return String(s == null ? "" : s).replace(/[&<>"']/g, c =>
    ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
}
function isWord(s) {
  s = String(s || "").trim();
  return s.length > 0 && s.length <= 30 && /^[A-Za-z][A-Za-z'\-]*$/.test(s);
}
function wordCardHtml(c) {
  const phon = [];
  if (c.ph_uk) phon.push('<span class="ph-tag">uk</span>/' + esc(c.ph_uk) + '/' +
    (c.ph_uk_url ? '<span class="ph-play" data-src="' + esc(c.ph_uk_url) + '" title="' + T('playUk') + '">🔊</span>' : ""));
  if (c.ph_us) phon.push('<span class="ph-tag">us</span>/' + esc(c.ph_us) + '/' +
    (c.ph_us_url ? '<span class="ph-play" data-src="' + esc(c.ph_us_url) + '" title="' + T('playUs') + '">🔊</span>' : ""));
  let h = '<div class="wcard">';
  h += '<div class="wcard-word">' + esc(c.word) + "</div>";
  if (phon.length) h += '<div class="wcard-phon">' + phon.join(" &nbsp; ") + "</div>";
  (c.parts || []).forEach(p => {
    h += '<div class="wcard-sym"><span class="wcard-part">' + esc(p.part) + "</span>" +
      esc((p.means || []).join("；")) + "</div>";
  });
  const ex = [];
  if (c.plural) ex.push(T("wcardPlural") + c.plural);
  if (c.past) ex.push(T("wcardPast") + c.past);
  if (c.past_part) ex.push(T("wcardPastPart") + c.past_part);
  if (c.ing) ex.push(T("wcardIng") + c.ing);
  if (c.third) ex.push(T("wcardThird") + c.third);
  if (ex.length) h += '<div class="wcard-ex">' + ex.map(e => "<b>" + esc(e) + "</b>").join(" &nbsp; ") + "</div>";
  (c.abbrs || []).forEach(p => {
    h += '<div class="wcard-abbr"><span class="wcard-part">' + esc(p.part) + "</span>" +
      esc((p.means || []).join("；")) + "</div>";
  });
  h += "</div>";
  return h;
}

async function translateNow() {
  const text = $("#sourceText").value.trim();
  if (!text) return;
  const sourceLang = $("#sourceLang").value;
  const targetLang = $("#targetLang").value;

  // ??????
  $$(".svc").forEach(el => {
    el.classList.remove("done", "error");
    el.querySelector(".svc-ms").textContent = "\u2026";
    const d = el.querySelector(".svc-detail");
    if (d) d.style.display = "none";
    const textEl = el.querySelector(".svc-detail .detail-text");
    if (textEl) textEl.textContent = "";
  });

  // ?????????????????????????
  await Promise.all($$(".svc:not(.hidden)").map(async el => {
    const svc = el.dataset.svc;
    try {
      const results = await A("Translate", text, sourceLang, targetLang, svc, true);
      if (results && results.length > 0) {
        const r = results[0];
        const ms = el.querySelector(".svc-ms");
        if (ms) ms.textContent = (r.elapsed_ms / 1000).toFixed(2) + "s";
        el.classList.toggle("done", r.ok);
        el.classList.toggle("error", !r.ok);
        const detail = el.querySelector(".svc-detail");
        if (detail) {
          detail.style.display = "block";
          const textEl = detail.querySelector(".detail-text");
          if (textEl) {
            textEl.textContent = r.ok ? r.text : (r.error ? T("noTranslatableErr", {e: shortErr(r.error)}) : T("noTranslatable"));
            textEl.classList.toggle("error-text", !r.ok || !r.text);
            // 金山詞霸：來源 auto + 單詞輸入 → 顯示單詞卡片（發音/釋義/變位）；
            // 手動選了來源語言則維持一般翻譯結果。卡片抓取失敗就照舊顯示文字。
            if (svc === "kingsoft" && sourceLang === "auto" && isWord(text) && r.ok) {
              try {
                const card = await A("KingsoftWordCard", text);
                if (card && card.found) {
                  textEl.innerHTML = wordCardHtml(card);
                  textEl.querySelectorAll(".ph-play").forEach(p => {
                    p.addEventListener("click", () => {
                      const a = new Audio(p.dataset.src);
                      a.play().catch(() => {});
                    });
                  });
                }
              } catch (e2) { /* 卡片失敗 → 維持一般翻譯文字 */ }
            }
          }
          const usable = r.ok && !!r.text.trim();
          detail.querySelectorAll(".detail-btn").forEach(b => { b.disabled = !usable; });
        }
      } else {
        const detail = el.querySelector(".svc-detail");
        if (detail) {
          detail.style.display = "block";
          const textEl = detail.querySelector(".detail-text");
          if (textEl) {
            textEl.textContent = T("noResult");
            textEl.classList.add("error-text");
          }
        }
      }
    } catch (e) {
      el.classList.add("error");
      el.classList.remove("done");
      const detail = el.querySelector(".svc-detail");
      if (detail) {
        detail.style.display = "block";
        const textEl = detail.querySelector(".detail-text");
        if (textEl) {
          textEl.textContent = T("transFail", {e: shortErr(e.message || String(e))});
          textEl.classList.add("error-text");
        }
      }
    }
  }));

  fitWindowHeightExact();
}
function renderResults(results) {
  // 移除所有翻譯中狀態（含未在結果中的服務）
  $$(".svc.busy").forEach(el => el.classList.remove("busy"));
  const keyMap = { "Google": "google", "彩雲": "caiyun", "金山": "kingsoft", "微軟內建": "msedge", "Yandex": "yandex", "微軟": "microsoft", "DeepL": "deepl", "Ollama": "ollama", "AI": "ai" };
  for (const r of results || []) {
    const key = keyMap[r.name] || r.name.toLowerCase();
    const el = document.querySelector(`.svc[data-svc="${key}"]`);
    if (!el) continue;
    const ms = el.querySelector(".svc-ms");
    if (ms) ms.textContent = (r.elapsed_ms / 1000).toFixed(2) + "s";
    const ok = !!r.ok && !!r.text;
    el.classList.toggle("done", ok);
    el.classList.toggle("error", !ok);
    const detail = el.querySelector(".svc-detail");
    if (detail) {
      detail.style.display = "block";
      const textEl = detail.querySelector(".detail-text");
      if (textEl) {
        // 服務無法翻譯時顯示簡短原因（shortErr 會把狀態碼轉成中文短名，不印長 HTML）
        textEl.textContent = ok ? r.text : (r.error ? T("noTranslatableErr", {e: shortErr(r.error)}) : T("noTranslatable"));
        textEl.classList.toggle("error-text", !ok);
      }
      // 僅在成功且內容非空時開放朗讀／複製
      const usable = ok && !!r.text.trim();
      detail.querySelectorAll(".detail-btn").forEach(b => { b.disabled = !usable; });
    }
  }
  // 每次翻譯後精確重算：結果可能比上次更短，需縮回避免下方留一大片空白
  fitWindowHeightExact();
}

// 服務顯示名（多語言）：svcDisplayName(code) 回目前語言的服務名稱。
const SVC_LABEL_KEY = {
  auto: "auto", google: "svcGoogle", caiyun: "svcCaiyun", kingsoft: "svcKingsoft",
  msedge: "svcMsedge", yandex: "svcYandex", microsoft: "svcMicrosoft",
  deepl: "svcDeepl", ollama: "svcOllama", ai: "svcAi",
};
function svcDisplayName(code) {
  const key = SVC_LABEL_KEY[code] || code;
  return T(key);
}

// i18n.js 的 applyI18n 用此函式重填「服務快速選取」標籤：
// 回目前選定服務的顯示名（state.service 未初始化前用 auto）。
window._serviceLabelMap = function () {
  return svcDisplayName(state.service || "auto");
};

// 語言預設：來源語言一律預設 auto（自動識別），目標語言跟介面語言走。
// 啟動回填與介面語言切換時都套用（切介面語言＝想用該語言看結果，目標語同步跟）。
const UI_LANG_TARGET = { "zh-TW": "zh-Hant", "zh-CN": "zh-Hans", "en": "en", "ja": "ja" };
// 介面放大：整頁 zoom 套到 <html>（WebView2/Chromium 支援）。
// 1.0 時清掉、恢復瀏覽器預設，不留殘值。套完觸發一次視窗高度重算——
// 放大後內容更高，視窗要跟著撐開（設定頁開啟時 guard 擋住，關閉時會補算）。
// 介面放大：整頁 zoom 套到 <html>（WebView2/Chromium 支援）。
// 實證（headless Edge 三探针）：innerHeight/offsetHeight/vh 不隨 zoom 變，
// 真實渲染 = ×z。所以同步 CSS 變數 --ui-zoom 給「蓋滿視口」的尺寸（÷z），
// 並觸發視窗高度重算（fit 計算已 ×z，見 fitWindowHeightExact）。
function applyZoom(zoom) {
  const z = parseFloat(zoom);
  const html = document.documentElement;
  if (!isFinite(z) || z <= 0) { html.style.zoom = ""; html.style.setProperty("--ui-zoom", "1"); return; }
  html.style.zoom = z === 1 ? "" : String(z);
  html.style.setProperty("--ui-zoom", String(z === 1 ? 1 : z));
  fitWindowHeight();
}

function syncLangDefaults() {
  const t = UI_LANG_TARGET[i18nLang()] || "zh-Hant";
  const s = $("#sourceLang");
  const g = $("#targetLang");
  if (s && s.querySelector('option[value="auto"]')) s.value = "auto";
  if (g && g.querySelector('option[value="' + t + '"]')) g.value = t;
  if (state.cfg) { state.cfg.SourceLang = "auto"; state.cfg.TargetLang = t; }
}

function cycleService() {
  const order = ["auto", "google", "caiyun", "kingsoft", "msedge", "yandex", "microsoft", "deepl", "ollama", "ai"];
  
  const i = order.indexOf(state.service);
  const n = (i + 1) % order.length;
  state.service = order[n];
  $("#serviceLabel").textContent = svcDisplayName(order[n]);
  onSourceChange();
}

// 歷史前後導航（navHistory / keyOfService）已移除：
// 工具列「上一個／下一個」按鈕已換成「清空輸入框」，歷史改由歷史面板點擊貼上。

function renderHistory(list) {
  const box = $("#historyList");
  box.innerHTML = "";
  $("#histCount").textContent = list.length;
  if (!list.length) {
    box.innerHTML = '<div style="color:var(--text-dim);text-align:center;padding:20px">' + T("noHist") + '</div>';
    return;
  }
  list.forEach(h => {
    const div = document.createElement("div");
    div.className = "hist-item";
    div.innerHTML = `
      <div class="hist-src"></div>
      <div class="hist-tgt"></div>
      <div class="hist-meta"></div>
      <button class="hist-del" title="${T("histDelete")}">×</button>
    `;
    div.querySelector(".hist-src").textContent = h.source;
    div.querySelector(".hist-tgt").textContent = h.target;
    div.querySelector(".hist-meta").textContent = `${h.source_lang} → ${h.target_lang} ・ ${h.service}`;
    div.addEventListener("click", () => {
      // 點歷史：先清空來源輸入框，再貼上該筆原文（避免殘留舊文字混入）
      const src = $("#sourceText");
      src.value = "";
      src.value = h.source;
      $("#historyPanel").style.display = "none";
      src.focus();
      onSourceChange();
    });
    div.querySelector(".hist-del").addEventListener("click", async (e) => {
      e.stopPropagation();
      await A("RemoveHistory", h.id);
      renderHistory(list.filter(x => x.id !== h.id));
    });
    box.appendChild(div);
  });
  // 診斷：一次印出 item 有無進 DOM、盒高、第一筆資料形態，定位「6 筆但空白」
  try {
    A("LogFrontend", "renderHistory: in=" + list.length + " dom=" + box.children.length
      + " boxH=" + box.offsetHeight + " firstKeys=" + (list[0] ? Object.keys(list[0]).join(",") : "null")
      + " firstSample=" + JSON.stringify(list[0] || {}).slice(0, 160));
  } catch (_) {}
}

async function onOcrFile(e) {
  const file = e.target.files[0];
  if (!file) return;
  const reader = new FileReader();
  reader.onload = async () => {
    const b64 = reader.result;
    try {
      // 引擎由後端依 config.OcrEngine 分派（Windows 內建 / RapidOCR），不再走 Ollama 備援
      const text = await A("OCRBase64", b64, state.cfg ? state.cfg.SourceLang : "");
      if (text) {
        $("#sourceText").value = text;
        onSourceChange();
        toast(T("imgOcrOk"));
      } else {
        toast(T("noText"));
      }
    } catch (err) {
      // Wails binding 回的錯誤是字串，不是 Error 物件；err.message 會 undefined
      toast(T("ocrFail", {e: (err && err.message) || String(err)}));
    }
  };
  reader.readAsDataURL(file);
  e.target.value = "";
}

// 朗讀指定文字：來源框與各結果欄共用（結果欄用目標語言）
let speaking = false;
let synthGen = 0; // 停止／重按時 +1；合成結果回來後比對，過期就丟掉，避免重按時多組音聲疊播

async function speakText(text, lang) {
  if (!text) return;
  let cfg = state.cfg;
  if (!cfg || !cfg.TTS) cfg = await getConfig();
  if (!cfg || !cfg.TTS) return;

  // 新朗讀前先停止舊的
  if (speaking) await stopSpeaking();
  const gen = synthGen; // 本次朗讀的世代
  speaking = true;
  setSpeakActive(true);

  if (cfg.TTS.Engine === "sapi") {
    let voice = "";
    const mode = cfg.TTS.VoiceMode || "auto";

    if (mode === "fixed") {
      // 預設語音：固定使用指定語音
      voice = cfg.TTS.Voice || "auto";
    } else if (mode === "per_lang") {
      // 各語言指定聲音：根據目標語言選對應語音
      const langLower = lang.toLowerCase();
      if (langLower.startsWith("zh")) {
        voice = cfg.TTS.VoiceZh || "";
      } else if (langLower.startsWith("en")) {
        voice = cfg.TTS.VoiceEn || "";
      } else if (langLower.startsWith("ja")) {
        voice = cfg.TTS.VoiceJa || "";
      } else {
        voice = "";
      }
      // 若該語言未指定語音，回退到自動選擇
      if (!voice) {
        try {
          voice = await A("SapiVoiceByLang", lang);
        } catch (e) {
          voice = "";
        }
      }
    } else {
      // auto：自動偵測語言並選擇對應語音
      try {
        voice = await A("SapiVoiceByLang", lang);
      } catch (e) {
        voice = "";
      }
    }
    // 如果 voice 是 "auto" 或空字串，直接傳空字串讓後端用預設
    if (!voice || voice === "auto") voice = "";

    try {
      await A("SapiSpeak", text, voice, cfg.TTS.Speed);
    } catch (e) {
      const msg = (e && (e.message || e.toString())) || T("errUnknown");
      toast(T("ttsFail", {e: msg}));
    }
  } else {
    // Edge TTS：依播放器設定分路
    const edgeVoice = cfg.TTS.EdgeVoice || "";
    const player = cfg.TTS.Player || "webview";
    if (player === "webview") {
      // 內建 WebView：逐段合成 + 播放（進行中三個朗讀鍵閃動提示，不另彈 toast）
      const chunks = await A("SplitForSpeech", text);
      const list = chunks || [text];
      for (const c of list) {
        try {
          const seg = await A("EdgeSynthesizeOne", c, lang, edgeVoice, cfg.TTS.Speed);
          if (synthGen !== gen) return; // 已被停止或重按，丟掉過期結果
          playSegment(seg);
        } catch (e) {
          if (synthGen !== gen) return;
          toast(T("ttsFail", {e: e.message}));
          break;
        }
        await new Promise(r => setTimeout(r, 150));
      }
    } else {
      // 外部播放器（mpv / 系統預設）：整段合成一次（後端內部切塊串接成單一 mp3），
      // 交給外部播放器；三個朗讀鍵閃動提示合成進行中。
      try {
        const seg = await A("EdgeSynthesizeOne", text, lang, edgeVoice, cfg.TTS.Speed);
        if (synthGen !== gen) return; // 過期（已停／重按），不啟動外部播放
        await A("EdgePlayExternal", seg.audio_base64, player);
      } catch (e) {
        if (synthGen === gen) toast(T("ttsFail", {e: (e && e.message) || e}));
      }
    }
  }
  speaking = false;
  setSpeakActive(false);
}

// 停止所有朗讀（SAPI 停播 + 切斷 Edge 串流）
async function stopSpeaking() {
  synthGen++; // 讓進行中的合成結果過期，避免舊音聲再觸發
  try {
    await A("SapiStop");
  } catch (e) {}
  // 外部播放器（mpv）也要停
  try {
    await A("StopExternalSpeak");
  } catch (e) {}
  // 停止 WebView 內所有正在播放的音訊
  $$("audio").forEach(a => { try { a.pause(); } catch (e) {} });
  speaking = false;
  setSpeakActive(false);
}

function setSpeakActive(on) {
  // 同步工具列「朗讀」鍵與各結果欄朗讀鍵的視覺狀態
  $("#btnSpeak").classList.toggle("speaking", on);
  $("#btnSpeakLabel").textContent = on ? T("stop") : T("speak");
  $("#btnSpeak").title = on ? T("stopSpeak") : T("speak");
  document.querySelectorAll(".detail-speak").forEach(b => b.classList.toggle("speaking", on));
}

// 內建截圖選區：BeginScreenShot 後視窗全屏顯示截圖，拖框選一段文字，
// 放開即裁剪該區 → OCRBase64 → 填入輸入框；Esc 取消。
let shotActive = false;

function openShotSelect(shot) {
  if (!shot || !shot.base64) return;
  shotActive = true;
  const ov = document.createElement("div");
  ov.style.cssText = "position:fixed;inset:0;z-index:9000;background:#000;cursor:crosshair;user-select:none;overflow:hidden;";
  const img = document.createElement("img");
  img.src = "data:image/png;base64," + shot.base64;
  img.style.cssText = "position:absolute;pointer-events:none;";
  ov.appendChild(img);
  // contain 版式：圖片等比 letterbox，算出顯示區左上角 (dx,dy) 與縮放比 (scale)。
  // 即使視窗沒放大成全屏，選取依然可用、裁切座標也準確。
  // 座標空間（CSS zoom 實證，_research/zoommouse.html）：
  //   - getBoundingClientRect 與真實滑鼠 clientX/Y 都在「放大後」（物理/DIP）空間；
  //   - clientWidth 與 style.*（布局）在未放大空間，渲染 = 布局 ×z。
  // 所以統一用放大後空間算 scale/dx/dy；style 值要 ÷z 換回布局 px。
  // z=1 時兩空間重疊，行為不變。
  const clamp = (v, lo, hi) => Math.max(lo, Math.min(hi, v));
  let dx = 0, dy = 0, scale = 1;
  const stylePx = v => v / effectiveZoom(); // 放大後 px → 布局 px
  function fitLayout() {
    const r = ov.getBoundingClientRect(); // 放大後物理 px
    const cw = r.width || 1, ch = r.height || 1;
    scale = Math.min(cw / shot.width, ch / shot.height);
    dx = (cw - shot.width * scale) / 2;
    dy = (ch - shot.height * scale) / 2;
    img.style.left = stylePx(dx) + "px";
    img.style.top = stylePx(dy) + "px";
    img.style.width = stylePx(shot.width * scale) + "px";
    img.style.height = stylePx(shot.height * scale) + "px";
  }
  const rect = document.createElement("div");
  rect.style.cssText = "position:absolute;display:none;border:2px solid #4f8cff;box-shadow:0 0 0 99999px rgba(0,0,0,.45);pointer-events:none;";
  ov.appendChild(rect);
  const tip = document.createElement("div");
  tip.textContent = T("shotTip");
  tip.style.cssText = "position:absolute;top:8px;left:50%;transform:translateX(-50%);background:rgba(0,0,0,.65);color:#fff;padding:6px 14px;border-radius:8px;font-size:13px;";
  ov.appendChild(tip);
  document.body.appendChild(ov);
  fitLayout();
  // 視窗在 Go 端放大後保持隱藏；選區 UI（黑底＋提示）掛好、base64 圖載入後
  // 再等 150ms 讓遮罩層真正畫上屏，才 RevealScreenShot 顯示 → 全屏選區畫面
  // 一次到位，不再閃一幀舊 UI（complete=true 不等於已 paint）。
  let revealed = false;
  const reveal = () => {
    if (revealed) return;
    revealed = true;
    A("RevealScreenShot").catch(() => {});
  };
  const ready = () => { fitLayout(); setTimeout(reveal, 150); };
  if (img.complete) { ready(); } else { img.onload = ready; }
  // 視窗放大是異步的：初排時客戶區可能還是 400px 小視窗 → 圖片被縮到左上一小條。
  // 持續重排到放大完成（resize 事件 + 間隔輪詢），圖片才長滿整個大視窗。
  window.addEventListener("resize", fitLayout);
  const fitTimer = setInterval(fitLayout, 250);

  let x0 = 0, y0 = 0, dragging = false;

  function cancel() {
    document.removeEventListener("keydown", onKey, true);
    window.removeEventListener("resize", fitLayout);
    clearInterval(fitTimer);
    A("EndScreenShot"); // 視窗還原原大小位置
    ov.remove();
    shotActive = false;
  }
  const onKey = (e) => { if (e.key === "Escape") { cancel(); toast(T("shotCanceled")); } };
  document.addEventListener("keydown", onKey, true);

  ov.addEventListener("mousedown", (e) => {
    fitLayout(); // 用最新客戶區重排再取座標，避免舊布局偏掉
    dragging = true;
    x0 = clamp(e.clientX - dx, 0, shot.width * scale);   // image 像素座標
    y0 = clamp(e.clientY - dy, 0, shot.height * scale);
    rect.style.display = "block";
    tip.style.display = "none";
    e.preventDefault();
  });
  ov.addEventListener("mousemove", (e) => {
    if (!dragging) return;
    const x1 = clamp(e.clientX - dx, 0, shot.width * scale);
    const y1 = clamp(e.clientY - dy, 0, shot.height * scale);
    rect.style.left = stylePx(dx + Math.min(x0, x1)) + "px";
    rect.style.top = stylePx(dy + Math.min(y0, y1)) + "px";
    rect.style.width = stylePx(Math.abs(x1 - x0)) + "px";
    rect.style.height = stylePx(Math.abs(y1 - y0)) + "px";
  });
  ov.addEventListener("mouseup", (e) => {
    if (!dragging) return;
    dragging = false;
    fitLayout();
    const x1 = clamp(e.clientX - dx, 0, shot.width * scale);
    const y1 = clamp(e.clientY - dy, 0, shot.height * scale);
    // 裁切用 image 原始像素座標（drawImage 的 source rect 單位）
    const sx = Math.min(x0, x1) / scale, sy = Math.min(y0, y1) / scale;
    const sw = Math.abs(x1 - x0) / scale, sh = Math.abs(y1 - y0) / scale;
    cancel(); // 先還原視窗再 OCR（避免停留在全屏）
    if (sw < 8 || sh < 8) { toast(T("selTooSmall")); return; }
    const c = document.createElement("canvas");
    c.width = Math.max(1, Math.round(sw));
    c.height = Math.max(1, Math.round(sh));
    c.getContext("2d").drawImage(img, sx, sy, sw, sh, 0, 0, c.width, c.height);
    const b64 = c.toDataURL("image/png").split(",")[1];
    A("OCRBase64", b64, state.cfg ? state.cfg.SourceLang : "").then(text => {
      if (text) {
        $("#sourceText").value = text;
        onSourceChange();
        toast(T("shotOk"));
      } else {
        toast(T("noText"));
      }
    }).catch(err => toast(T("ocrFail", {e: (err && err.message) || String(err)})));
  });
}

async function doSpeak() {
  const text = $("#sourceText").value.trim();
  if (!text) return;
  await speakText(text, $("#targetLang").value);
}

function playSegment(seg) {
  const a = new Audio("data:audio/mpeg;base64," + seg.audio_base64);
  a.play().catch(() => {});
}

function toast(msg) {
  const t = document.createElement("div");
  t.textContent = msg;
  t.style.cssText = "position:fixed;bottom:14px;left:50%;transform:translateX(-50%);background:var(--card);border:1px solid var(--border);padding:8px 16px;border-radius:8px;font-size:13px;z-index:200;";
  document.body.appendChild(t);
  setTimeout(() => t.remove(), 2500);
}

// Wails 把 binding 注入 window.go 的時機比 DOMContentLoaded 晚，
// 所以「輪詢等待」binding 就緒再 init，避免第一次呼叫失敗。
// 包名是 Go struct 的 import path（gotranslate/internal/app），用 findApp() 動態偵測。
window.addEventListener("DOMContentLoaded", () => {
  const start = Date.now();
  const tryBoot = () => {
    if (findApp()) {
      init();
      return;
    }
    if (Date.now() - start > 10000) {
      // 超時仍 init（畫面先顯示），binding 呼叫失敗會有 toast 提示
      console.warn("等待 Wails binding 超時，仍執行 init");
      init();
      return;
    }
    setTimeout(tryBoot, 80);
  };
  tryBoot();
});
