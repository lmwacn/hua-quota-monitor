"use strict";
(() => {
  const bridge = window.chrome?.webview;
  const send = action => window.tideSend ? window.tideSend(action) : bridge.postMessage(action);
  const $ = selector => document.querySelector(selector);
  const main = $("main"), tabs = $("nav"), search = $("#search"), status = $("#status");
  const primary = $("#primary"), refresh = $("#refresh"), popup = $("#popup"), shade = $("#shade");
  const motion = matchMedia("(prefers-reduced-motion: reduce)");
  const scroll = [0, 0, 0];
  let page = 0, expanded, showAll = false, model = {}, panel = {}, dragging, anchor;
  let queued, signature, selecting = false;

  function el(tag, cls = "", text = "") {
    const node = document.createElement(tag);
    node.className = cls;
    node.textContent = text;
    return node;
  }
  function row(...nodes) {
    const box = el("div", "row");
    box.append(...nodes);
    return box;
  }
  function text(value, cls = "") {
    const node = el("span", "truncate " + cls, value);
    node.title = value;
    return node;
  }
  function button(title, cls, action, disabled = false) {
    const control = el("button", cls, title);
    control.disabled = disabled;
    if (typeof action === "function") control.onclick = () => action(control);
    else {
      control.dataset.action = action;
      control.onclick = () => send(action);
    }
    return control;
  }
  const icons = {
    refresh:"M19 5v6h-6 M19 11a8 8 0 1 0-1 6",
    power:"M12 2v10 M6 5a9 9 0 1 0 12 0",
    plus:"M12 4v16 M4 12h16",
    chart:"M3 3v18h18 M6 15l5-6 4 3 6-7",
    tick:"M4 12l5 5L20 6",
    pin:"M13 3l8 8-4 1-4 4v4l-9-9h4l4-4z M9 15l-6 6",
    grip:"M8 5h.1M16 5h.1M8 12h.1M16 12h.1M8 19h.1M16 19h.1",
    right:"M9 5l7 7-7 7",
    shield:"M12 2l8 3v7q-1 6-8 10-7-4-8-10V5z M8 11l3 3 5-5",
    chip:"M5 5h14v14H5zM9 9h6v6H9z M9 2v3m6-3v3m-6 14v3m6-3v3M2 9h3m-3 6h3m14-6h3m-3 6h3",
    display:"M3 4h18v13H3z M12 17v3m-5 0h10",
    terminal:"M2 4h20v16H2z M6 8l4 4-4 4m6 0h5",
    link:"M9 14l6-6m-6 1 5-5a4 4 0 0 1 6 6l-4 4M8 10l-4 4a4 4 0 0 0 6 6l5-5",
    download:"M12 3v12m-5-5 5 5 5-5M4 15v5h16v-5",
    bar:"M2 6h20v12H2zM6 12h2m4 0h6",
    move:"M12 3v18M3 12h18M9 6l3-3 3 3M9 18l3 3 3-3M6 9l-3 3 3 3M18 9l3 3-3 3"
  };
  function icon(name, filled = false) {
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    const path = document.createElementNS(svg.namespaceURI, "path");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("aria-hidden", "true");
    path.setAttribute("d", icons[name]);
    path.setAttribute("stroke", "currentColor");
    path.setAttribute("fill", filled ? "currentColor" : "none");
    path.setAttribute("stroke-width", name === "grip" || name === "tick" ? 3.5 : 1.8);
    path.setAttribute("stroke-linecap", "round");
    path.setAttribute("stroke-linejoin", "round");
    svg.append(path);
    return svg;
  }
  function describe(node, title) {
    node.title = title;
    node.setAttribute("aria-label", title);
    return node;
  }
  function toggle(title, checked, action, disabled) {
    const control = describe(button("", "switch", action, disabled), title);
    control.setAttribute("role", "switch");
    control.setAttribute("aria-checked", !!checked);
    return control;
  }

  // 保留原按钮和菜单，等拖动、选择或确认结束再应用最新状态。
  function drain() {
    if (!queued || anchor || dragging || selecting) return;
    const latest = queued;
    queued = null;
    update(latest);
  }
  function dismiss() {
    shade.hidden = true;
    const focus = anchor;
    anchor = null;
    popup.replaceChildren();
    focus?.focus({preventScroll:true});
    drain();
  }
  function position() {
    if (!anchor) return;
    const rect = anchor.getBoundingClientRect();
    const w = popup.offsetWidth, h = popup.offsetHeight;
    let left = Math.min(rect.left, innerWidth - w - 8);
    let top = rect.bottom + 5;
    if (popup.querySelector(".dialog") && rect.left > w + 12) {
      left = rect.left - w - 6;
      top = (rect.top + rect.bottom - h) / 2;
    } else if (top + h > innerHeight - 8) top = rect.top - h - 5;
    popup.style.left = Math.max(8, left) + "px";
    popup.style.top = Math.max(8, Math.min(innerHeight - h - 8, top)) + "px";
  }
  function openPopup(trigger, contents, title) {
    anchor = trigger;
    shade.hidden = false;
    popup.replaceChildren(contents);
    popup.setAttribute("role", "dialog");
    popup.setAttribute("aria-label", title);
    position();
    popup.querySelector("input:enabled,button:enabled,summary")?.focus({preventScroll:true});
  }
  function menu(trigger, entries) {
    const contents = document.createDocumentFragment();
    for (const entry of entries) {
      let item;
      if (entry.separator) item = el("hr");
      else if (entry.children) {
        item = el("details");
        item.append(el("summary", "", entry.title));
        for (const child of entry.children) item.append(el("div", "subitem muted", child.title));
        item.ontoggle = position;
      } else if (entry.action) {
        item = button(entry.title, entry.action.startsWith("delete:") ? "error" : "", () => {
          dismiss();
          send(entry.action);
        });
      } else item = el("div", "subitem muted", entry.title);
      if (entry.tooltip) item.title = entry.tooltip;
      contents.append(item);
    }
    openPopup(trigger, contents, trigger.title || trigger.textContent);
  }
  function confirmSwitch(trigger, account) {
    const box = el("div","dialog"), title = "切换到「" + account.label + "」？";
    box.append(el("h3","",title), el("p","",panel.switch_message),
      row(button("取消","",dismiss), button("确认切换","primary",() => {
        dismiss();
        if (panel.accounts.some(a => a.name === account.name && !a.active && !a.auth_required))
          send("activate-confirmed:" + account.name);
      })));
    openPopup(trigger, box, title);
  }
  shade.onpointerdown = e => {if (e.target === shade) {e.preventDefault();dismiss();}};
  addEventListener("resize",position);
  addEventListener("keydown", e => {
    if (e.key === "Escape") {
      if (anchor) dismiss();
      else if (dragging) endDrag(false);
      else if (!search.hidden && search.value) {search.value = "";search.oninput();}
      else if (showAll) navigate(1);
      else send("close");
      e.preventDefault();
    } else if (anchor && e.key === "Tab") {
      const items = Array.from(popup.querySelectorAll("input:enabled,button:enabled,summary"));
      items[(items.indexOf(document.activeElement) + (e.shiftKey ? -1 : 1) + items.length) % items.length]?.focus();
      e.preventDefault();
    }
  });

  function cards() {return Array.from(main.querySelectorAll(".account"));}
  function moveCard(card, before) {
    if (card.nextElementSibling === before || card === before) return;
    const prior = cards().map(node => [node, node.offsetTop]);
    main.insertBefore(card, before);
    if (!motion.matches) for (const [node, top] of prior) {
      const dy = top - node.offsetTop;
      if (dy && node !== card) node.animate([{transform:"translateY("+dy+"px)"},{transform:"none"}],{duration:145,easing:"ease-out"});
    }
  }
  function saveOrder() {
    const names = cards().map(card => card.dataset.name);
    if (names.some((name,i) => name !== panel.accounts[i].name)) send("reorder:" + JSON.stringify(names));
  }
  function endDrag(save) {
    if (!dragging) return;
    const {card,copy} = dragging;
    dragging = null;
    card.classList.remove("dragging");
    copy.remove();
    if (save) saveOrder();
    else render();
    drain();
  }
  function setupGrip(grip, card) {
    grip.onkeydown = e => {
      if (!["ArrowDown","ArrowUp"].includes(e.key)) return;
      e.preventDefault();
      if (e.key === "ArrowUp" && card.previousElementSibling?.querySelector(".grip"))
        moveCard(card,card.previousElementSibling);
      if (e.key === "ArrowDown" && card.nextElementSibling)
        moveCard(card,card.nextElementSibling.nextElementSibling);
      grip.focus();
      saveOrder();
    };
    grip.onpointerdown = e => {
      if (e.button || dragging) return;
      const rect = card.getBoundingClientRect();
      const copy = card.cloneNode(true);
      copy.classList.add("drag-copy");
      copy.inert = true;
      Object.assign(copy.style,{width:rect.width+"px",left:rect.left+"px",top:rect.top+"px"});
      document.body.append(copy);
      card.classList.add("dragging");
      dragging = {card,copy,offset:e.clientY - rect.top};
      main.setPointerCapture(e.pointerId);
    };
  }
  main.onpointermove = e => {
    if (!dragging) return;
    const {card,copy,offset} = dragging;
    copy.style.top = e.clientY - offset + "px";
    const bounds = main.getBoundingClientRect();
    if (e.clientY < bounds.top+25) main.scrollTop -= 10;
    if (e.clientY > bounds.bottom-25) main.scrollTop += 10;
    const next = cards().find(node => node !== card && node.querySelector(".grip") &&
      main.offsetTop + node.offsetTop - main.scrollTop + node.offsetHeight/2 > e.clientY);
    moveCard(card,next || null);
  };
  main.onpointerup = () => endDrag(true);
  main.onlostpointercapture = () => endDrag(false);
  addEventListener("blur", () => {endDrag(false);if (anchor) dismiss();});

  function meter(win, unavailable) {
    const cell = el("div","meter " + (win?.level || ""));
    const period = win?.label === "周额度" ? "本周" : win?.label === "月额度" ? "本月" : win?.label;
    const head = row(text(period ? period + "剩余" : unavailable ? "额度暂不可用" : "暂无额度"),el("b","",win?.remaining || "—"));
    const track = el("div","track"), fill = el("i");
    fill.style.width = Math.min(100,Math.max(0,(win?.fraction || 0)*100)) + "%";
    track.append(fill);
    const reset = el("div","reset truncate",win?.reset_countdown);
    if (win?.reset) reset.title = win.reset + " 重置";
    cell.append(head,track,reset);
    return cell;
  }
  function accountCard(a, filtered) {
    const card = el("article","card account" + (a.active ? " active" : ""));
    card.dataset.name = a.name;
    const head = row();
    head.classList.add("head");
    if (!a.selected && !filtered) {
      const grip = describe(el("button","icon grip"),"拖动或按上下键调整顺序");
      grip.append(icon("grip"));
      setupGrip(grip,card);
      head.append(grip);
    }
    if (a.active) {
      const tick = describe(el("span","tick"),"当前登录");
      tick.append(icon("tick"));
      head.append(tick);
    }
    const name = el("strong","truncate"+(a.auth_required ? " error" : ""),a.label);
    name.title = a.label;
    head.append(name);
    if (a.plan) head.append(text(a.plan,"plan" + (a.plan === "PLUS" ? " plus" : "")));
    const actions = (a.actions || []).filter(e => e.action);
    const has = op => actions.some(e => e.action.startsWith(op+":"));
    if (a.selected || has("select")) {
      const pin = a.selected ? el("span","icon pinned") : button("","icon","select:"+a.name);
      pin.append(icon("pin",a.selected));
      head.append(describe(pin,a.selected ? "已置顶" : "置顶并显示此账号的额度"));
    }
    const more = button("•••","icon more",trigger => {
      const entries = actions.filter(e => !/^(activate|select):/.test(e.action) && !(a.auth_required && e.action.startsWith("reauthorize:")));
      if (a.detail?.length) entries.push({separator:true}, ...a.detail);
      menu(trigger,entries);
    });
    head.append(describe(more,a.label+" 的更多操作"));
    if ((a.auth_required || a.resume_auth) && has("reauthorize"))
      head.append(button(a.resume_auth ? "继续授权" : "重新授权","login error",
        (a.resume_auth ? "reopen-login:" : "reauthorize:")+a.name,!a.resume_auth && panel.account_busy));
    else if (has("activate")) head.append(button("切换登录 ›","login",trigger => confirmSwitch(trigger,a),panel.account_busy));
    card.append(head);
    const summary = [a.cached && "缓存", a.auth_required && "需重新授权"].filter(Boolean);
    if (summary.length) card.append(el("div","muted",summary.join(" · ")));
    const meters = el("div","meters");
    if (a.five_hour && a.weekly) meters.append(meter(a.five_hour),meter(a.weekly));
    else {
      const single = meter(a.summary,a.unavailable);
      single.classList.add("wide");
      meters.append(single);
    }
    const other = (a.other || []).slice(a.five_hour || a.weekly ? 0 : 1);
    for (const [i,win] of other.entries()) {
      const extra = meter(win);
      if (i%2===0 && i===other.length-1) extra.classList.add("wide");
      meters.append(extra);
    }
    card.append(meters);
    if (a.card_hint) {
      const hint = el("div","credit muted truncate",a.card_hint);
      hint.title = a.card_tooltip || a.card_hint;
      card.append(hint);
    }
    if (panel.gateway_running && typeof a.route_enabled === "boolean") {
      const check = button("参与路由","check row","gateway-account:"+a.name);
      check.setAttribute("role","checkbox");
      check.setAttribute("aria-checked",a.route_enabled);
      const controls = row(describe(check,a.label+" 参与路由"));
      controls.classList.add("routing");
      if (a.route_enabled && panel.weighted) {
        const weight = row(el("span","muted","权重"),
          describe(button("−","","weight-down:"+a.name,a.weight<=1),"降低权重"),
          el("b","",a.weight), describe(button("+","","weight-up:"+a.name,a.weight>=10),"提高权重"));
        weight.classList.add("weight");
        controls.append(weight);
      }
      card.append(controls);
    }
    return card;
  }
  function accounts() {
    const q = search.value.trim().toLowerCase();
    const result = (panel.accounts || []).filter(a => !q || [a.label,a.plan].some(s => s?.toLowerCase().includes(q)));
    if (!result.length) main.append(el("p","empty",q ? "没有匹配的账号" : "暂无账号"));
    for (const a of result) main.append(accountCard(a,!!q));
  }

  function takeoverStatus(c, inactive) {
    if (c.problem) return ["接管异常","error"];
    if (c.reload_state) return [c.reload_state,c.retry_reload || c.reload_state.endsWith("失败") ? "error" : "wait"];
    if (!c.managed) return inactive;
    return c.failure ? ["转发异常","error"] : c.verified ? ["已接管","good"] : ["已配置","muted"];
  }
  function connection() {
    const c = panel.takeover || {};
    if (panel.gateway_error) return ["网关异常","error"];
    return takeoverStatus(c,panel.gateway_running ? ["网关运行中","good"] : ["网关已关闭",""]);
  }
  function routeEntry(r) {
    const item = el("article","request"), usage = r.tokens;
    const open = expanded === r.id;
    const title = button("","row",() => {expanded = open ? undefined : r.id;render();});
    title.setAttribute("aria-expanded",open);
    const good = r.code >= 200 && r.code < 300 && !r.status.startsWith("已中断");
    const dot = el("i","dot " + (r.status==="处理中" ? "wait" : good ? "good" : "error"));
    title.append(dot,text((r.model || "请求")+" · "+r.time),icon("right"));
    const path = r.accounts?.length ? r.accounts.join(" → ") : "尚未转发";
    const info = row(text(path),text(r.status,"muted"));
    info.classList.add("split");
    item.append(title,info);
    if (usage) {
      const speed = text(usage.speed+" Token/s","speed");
      speed.title = "根据非推理输出量及首末输出片段间隔估算";
      const tokens = row(text("输入 "+usage.input+" · 输出 "+usage.output),speed);
      tokens.classList.add("split","muted");
      item.append(tokens);
    }
    if (open) {
      const details = ["#"+r.id+"  "+(r.strategy || "尚未分配"),path,"隐私脱敏 · "+(r.privacy || "尚未检测")];
      if (r.request_size) details.push("请求大小 · "+r.request_size);
      if (r.failure) details.push("失败原因 · "+r.failure);
      if (usage) details.push("合计 "+(usage.input+usage.output)+" Token · 推理 "+usage.reasoning);
      item.append(el("div","details muted",details.join("\n")));
    }
    return item;
  }
  function editCompressionModel(trigger) {
    const box = el("div","dialog"), input = el("input");
    input.value = panel.compression_model || "";
    input.placeholder = "跟随当前模型";
    input.setAttribute("aria-label","压缩模型 ID");
    input.spellcheck = false;
    input.autocomplete = "off";
    input.style.cssText = "width:100%;padding:6px 8px;background:var(--pale);margin-bottom:10px";
    const save = () => {
      const name = input.value.trim();
      dismiss();
      send("gateway-compression-model:"+(name || "follow"));
    };
    input.onkeydown = e => {if (e.key==="Enter" && !e.isComposing) save();};
    box.append(el("h3","","压缩模型"),el("p","","输入模型 ID，仅用于智能压缩。留空则跟随当前模型。"),
      input,row(button("取消","",dismiss),button("保存","primary",save)));
    openPopup(trigger,box,"压缩模型");
    input.select();
  }

  function compressionCard(busy) {
    const card = el("section","card"), head = row(el("h2","","上下文管理"));
    head.classList.add("split");
    const index = ["smart","native","local"].indexOf(panel.compression_mode || "smart");
    if (index===0) {
      const name = panel.compression_model || "跟随当前模型";
      const edit = describe(button(name+" ›","link truncate",editCompressionModel,busy),"压缩模型，"+name);
      edit.style.maxWidth = "65%";
      edit.dataset.action = "compression-model";
      head.append(edit);
    }
    const modes = el("div","segments strategy");
    modes.style.setProperty("--index",index);
    modes.setAttribute("role","group");
    modes.setAttribute("aria-label","上下文压缩方式");
    modes.setAttribute("aria-describedby","compression-hint");
    ["smart","native","local"].forEach((mode,i) => {
      const control = button(["智能压缩","原生压缩","本地压缩"][i],"","gateway-compression:"+mode,busy);
      control.setAttribute("aria-pressed",i===index);
      modes.append(control);
    });
    const shared = "恢复旧会话时可将本机摘录发给参与账号。会话关闭后自动转换，转换前需通过 Tide 续接。";
    const hint = el("p","description muted",[
      "调用一次模型，失败时改用本地摘录。"+shared,
      "由 Codex 原生压缩。加密摘要可能只能由原账号续接。",
      "仅在本机摘录，不调用模型压缩。"+shared
    ][index]);
    hint.id = "compression-hint";
    card.append(head,modes,hint);
    return card;
  }

  function requestHistory(rows) {
    const back = button("‹ 返回","link",()=>navigate(1));
    const bar = row(back,el("h3","","全部请求"));
    bar.classList.add("history-bar");
    main.append(bar);
    if (!rows.length) main.append(el("p","empty","暂无网关请求"));
    for (const r of rows) main.append(routeEntry(r));
  }
  function liveRoute(rows) {
    const active = rows.filter(entry=>entry.status==="处理中");
    const title = active.length ? "实时转发 · "+active.length+" 个处理中" : "实时转发";
    const head = row(el("h3","",title),button("全部 ›","link",()=>navigate(1,true)));
    head.classList.add("split","requests");
    main.append(head);
    const r = active[0] || rows[0];
    if (!r) {
      main.append(el("p","empty","暂无网关请求"));
      return;
    }
    const pending = r.status==="处理中";
    const good = r.code>=200 && r.code<300 && !r.status.startsWith("已中断");
    const account = r.accounts?.at(-1)?.replace(/ \(\d{3}\)$/,"") || (pending?"正在分配":"尚未转发");
    const flow = row(text(r.model || "请求"),el("i","flow-wire"),text(account));
    flow.classList.add("flow",pending?"live":good?"good":"error");
    const info = row(text(r.time),text(r.status));
    info.classList.add("split","muted");
    const card = el("section","card live-route");
    card.append(flow,info);
    main.append(card);
  }
  function routes() {
    const rows = panel.routes || [];
    if (showAll) return requestHistory(rows);
    const running = panel.gateway_running, c = panel.takeover || {};
    const gateway = el("section","card");
    const top = row(el("h2","","本地网关"),toggle("本地网关",running,"gateway-toggle",c.busy));
    top.classList.add("split");
    const address = row(el("code","truncate",panel.address),button("复制","link","copy-address"));
    address.classList.add("address","split");
    const strategy = el("div","segments strategy");
    const active = panel.weighted ? 1 : panel.round_robin ? 2 : 0;
    strategy.style.setProperty("--index",active);
    ["自动分配","按权重","轮询"].forEach((label,i) => {
      const control = button(label,"",["automatic","weighted","round-robin"][i]);
      control.setAttribute("aria-pressed",i===active);
      strategy.append(control);
    });
    const summary = !running ? "开启网关后可在「账号」页选择参与账号" : !panel.participating ?
      "请到「账号」页勾选参与路由的账号" : "参与账号 "+panel.participating+"　可用账号 "+panel.available;
    gateway.append(top,address,strategy,el("p","description muted"+(panel.gateway_error?" error":""),panel.gateway_error||summary));
    const take = el("section","card");
    const [state,cls] = c.busy && !c.problem && !c.reload_state ? ["处理中…",""] : takeoverStatus(c,["未接管","muted"]);
    const hint = !running ? "先开启本地网关" : !panel.available ? "暂无可用账号，请检查参与账号和额度" :
      c.managed ? (c.verified ? "已收到新会话请求，旧会话可能仍走原线路" : "在 Codex 发送新消息，确认请求经过 Tide") :
      "桌面端与 CLI 共用默认配置，保留当前登录";
    take.append(row(el("h2","","接管 Codex"),el("span","take "+cls,state),
      toggle("接管 Codex",c.managed,c.managed?"takeover-off":"takeover-on",c.busy || (!c.managed && (!running || !panel.available)))),
      el("p","description muted",c.problem || c.reload_hint || c.failure || hint));
    if (c.retry_reload && !c.problem) take.append(describe(button("重试","link","takeover-retry",c.busy),"重试连接 Codex 后台"));
    main.append(gateway,take,compressionCard(c.busy));
    const stats = panel.stats || {}, t = stats.tokens || {};
    const numbers = el("div","stats");
    const values = [stats.count??0,stats.success,stats.average,t.samples?t.input:null,t.samples?t.output:null,t.speed];
    ["今日请求","HTTP 成功率","平均耗时","输入 Token","输出 Token","平均 Token/s"].forEach((title,i) => {
      const cell = el("div","muted");
      const value = String(values[i] ?? "—");
      cell.append(el("b","truncate"+(value.length>9?" long":""),value),title);
      if (i===5) cell.title = "非推理输出 Token 数除以首末输出间隔，仅统计可测速请求。";
      else if (i>=3 && t.samples) cell.title = "今日 "+t.samples+" 次请求返回用量，共 "+(t.input+t.output)+" Token（含推理）";
      numbers.append(cell);
    });
    main.append(numbers);
    if (stats.warning) main.append(el("p","error muted",stats.warning));
    liveRoute(rows);
  }

  function setting(name, symbol, control, state) {
    const node = typeof control === "string" || typeof control === "function" ?
      button("","row setting",control) : row();
    node.classList.add("setting");
    node.append(icon(symbol),text(name,"name"));
    if (state) node.append(text(state,"muted"));
    if (node.tagName === "BUTTON") node.append(icon("right"));
    else if (control) node.append(control);
    return node;
  }
  function group(title,...entries) {
    const section = el("section","card settings");
    section.append(...entries);
    main.append(el("h3","group",title),section);
  }
  function select(title,options,selected) {
    const node = describe(el("select"),title);
    for (const [value,label] of options) node.add(new Option(label,value,false,value===selected));
    node.onpointerdown = () => {selecting=true;};
    node.onblur = () => {selecting=false;drain();};
    node.onchange = () => {const value=node.value;node.value=selected;selecting=false;send(value);drain();};
    return node;
  }
  function settings() {
    const prefs = panel.preferences || {}, state = panel.takeover || {};
    const top = panel.settings || [], entries = top.flatMap(item => item.children || [item]);
    const action = op => entries.find(item => item.action===op);
    const models = entries.filter(item => item.action?.startsWith("privacy-") && item.action!=="privacy-off");
    const choice = models.find(m=>m.checked)?.action || "privacy-off";
    const picker = select("本地识别模型",[["privacy-off","不使用模型"],...models.map(m=>[m.action,m.title])],choice);
    picker.disabled = !!panel.installing;
    const privacy = [];
    if (action("gateway-mask")) privacy.push(setting("自动识别密钥和邮箱","shield",toggle("自动识别密钥和邮箱",action("gateway-mask").checked,"gateway-mask")));
    if (models.length) privacy.push(setting("本地识别模型","chip",picker));
    if (privacy.length) group("隐私保护",...privacy);
    if (choice!=="privacy-off") main.append(el("p","muted model-state","模型状态 · "+(panel.installing?"正在准备…":prefs.model||"检测中…")));
    const clients = [setting("接管 Codex","display",()=>navigate(1),
      takeoverStatus(state,[prefs.desktop==="配置冲突"?"配置冲突":"前往路由"])[0])];
    if (action("gateway-profile")) clients.push(setting("安装独立 CLI 配置","terminal","gateway-profile",prefs.cli||"检测中…"));
    group("客户端接入",...clients);
    const general = [];
    if (action("sync")) general.push(setting(action("sync").title,"refresh","sync"));
    if (action("balance")) general.push(setting("悬浮条显示点数","bar",toggle("悬浮条显示点数",action("balance").checked,"balance")));
    const startup = prefs.startup==="已开启";
    general.push(startup || prefs.startup==="已关闭" ?
      setting("登录时启动","power",toggle("登录时启动",startup,startup?"startup-off":"startup-on")) :
      setting("登录时启动","power",null,prefs.startup || "检测中…"));
    group("通用",...general);
    const widget = model.widget;
    if (widget) {
      const position = row(button("任务栏左侧","link","widget-left"),button("右侧","link","widget-right"));
      const appearance = select("悬浮条背景",[["widget-readable","清晰"],["widget-translucent","半透明"]],
        widget.appearance==="translucent"?"widget-translucent":"widget-readable");
      group("悬浮条",setting("显示悬浮条","bar",toggle("显示悬浮条",!widget.hidden,"widget-toggle")),
        setting("固定当前位置","move",toggle("固定当前位置",widget.locked,"widget-lock")),
        setting("移动到","display",position),setting("背景","bar",appearance));
    }
    group("关于 Tide",setting("检查更新","download","check-release:1.0","v1.0"),setting("GitHub","link","github"));
  }

  function navigate(next, history=false) {
    if (dragging || (page===next && history===showAll)) return;
    if (!showAll) scroll[page] = main.scrollTop;
    const withinRoutes = page===1 && next===1;
    showAll = history;
    page=next;
    tabs.style.setProperty("--index",page);
    [...tabs.children].forEach((tab,i)=> i===page ? tab.setAttribute("aria-current","page") : tab.removeAttribute("aria-current"));
    main.setAttribute("aria-label",showAll?"全部请求":tabs.children[page].textContent);
    render(showAll ? 0 : scroll[page]);
    if (withinRoutes) main.querySelector(showAll ? ".history-bar button" : ".requests button")?.focus({preventScroll:true});
    if (!motion.matches) {
      const shift = withinRoutes ? (showAll ? 24 : -24) : 0;
      main.animate([{opacity:.35, transform:"translateX("+shift+"px)"},{opacity:1,transform:"none"}],{duration:160,easing:"ease-out"});
    }
    if (page===2) send("inspect-settings");
    if (page===1 && !withinRoutes) send("inspect-takeover");
  }
  function render(offset=main.scrollTop) {
    if (!model.panel) return;
    const focus = document.activeElement?.dataset.action;
    const count = panel.accounts?.length || 0;
    search.hidden = page!==0 || count<5;
    if (count<5) search.value="";
    main.replaceChildren();
    [accounts,routes,settings][page]();
    main.scrollTop=offset;
    if (focus) Array.from(main.querySelectorAll("[data-action]")).find(el=>el.dataset.action===focus)?.focus({preventScroll:true});
    primary.replaceChildren(icon(page?"chart":"plus"),page?"额度趋势":"添加账号");
    primary.onclick=()=>page ? send("dashboard") : menu(primary,panel.additions || []);
    const updated = panel.updating?"正在刷新…":panel.updated?"更新于 "+panel.updated:"";
    $("#stamp").textContent = page ? "" : [updated,panel.has_error?"部分查询失败":""].filter(Boolean).join(" · ");
  }
  function update(next) {
    if (anchor || dragging || selecting) {queued=next;return;}
    const prior = panel;
    model=next;
    panel=next.panel;
    const [title,cls] = connection();
    status.textContent=title;
    status.className="row "+cls;
    refresh.disabled=!!panel.updating;
    const notice = $("#notice");
    notice.hidden=!panel.notice;
    notice.textContent=notice.title=panel.notice || "";
    for (const node of [primary,$("#quit"),$("#stamp")]) node.hidden=!notice.hidden;
    // 其他页的请求进度不重建当前页，保持焦点、滚动和选择。
    const relevant = page===0 ? [panel.accounts,panel.account_busy,panel.gateway_running,panel.weighted,panel.updated,panel.has_error,panel.updating] :
      page===2 ? [panel.settings,panel.preferences,panel.installing,panel.takeover,model.widget] : panel;
    const nextSignature = JSON.stringify(relevant);
    if (signature!==nextSignature || !prior.accounts) render();
    signature=nextSignature;
  }
  window.tideReceive = data => {
    if (data?.page==="routes" || data==="show-routes") {
      if (anchor) dismiss();
      if (showAll) render(0); else navigate(1,true);
    } else if (data?.panel) update(data);
  };
  if (!window.tideSend) bridge?.addEventListener("message",e=>window.tideReceive(e.data));
  [...tabs.children].forEach((tab,i)=>tab.onclick=()=>navigate(i));
  status.onclick=()=>navigate(1);
  refresh.append(icon("refresh"));
  refresh.onclick=()=>{
    send("refresh");
    send("inspect-takeover");
    if (page===2) send("inspect-settings");
  };
  $("#quit").prepend(icon("power"));
  $("#quit").onclick=()=>send("quit");
  search.oninput=()=>render(0);
  send("ready");
})();
