// cairn: the chantier, in the Herdr app's right panel (next to Files and
// Changes). Written by cairn's install.sh --herdr-app; run it again to update it.
//
// cairn serve is the engine: it writes what to show to detail.json (the
// chantier's card and sections, the screen it is on and that screen's buttons,
// its confirmations) and runs what this panel asks with `cairn do`, the same
// code as the TUI's keys and clicks. Every key the TUI knows works here once
// the panel has the keyboard (a click on it).
import { View, div, image, svg } from "gpui-kit";
import { v_flex, h_flex, InputState, Input, Scrollbar, TextView } from "gpui-base";
import { agents, run, exec, readTextFile, watchFolder, nextCommand, theme, settings, props, openOverlay, closeOverlay, shared, setShared } from "herdr";
const FOLDED = "cairn.folded";

const CAIRN = "@CAIRN@";
const PATH = "@PATH@";
const DETAIL = "@DETAIL@";
const KEYS = { escape: "esc", enter: "enter", up: "up", down: "down", left: "left", right: "right", pageup: "pgup", pagedown: "pgdown", space: " ", tab: "tab" };

const folder = (path) => path.slice(0, path.lastIndexOf("/"));
const cairn = (...args) => exec("/usr/bin/env", ["PATH=" + PATH, "CAIRN_MUX=herdr-app", CAIRN, ...args]);
const open = (target) => exec("open", [target]);

// openHelp shows the keys in a window; each one is a click away.
export function openHelp() {
  openOverlay({ mod: "cairn-detail", kind: "dialog", props: { help: true }, width: 560, height: 620 });
}

function showPanel() {
  run("layout.show", { id: "panel" });
  run("layout.select", { stack: "panel-body", child: "cairn-detail" });
}

// bar draws the tasks' progress as the TUI does (█ done, ▓ under way, ░ left):
// the filled parts slide when a task moves. Nothing loops: a looping
// animation redraws the whole window at every tick, the plan's long markdown
// included, and kept Herdr at 100 % CPU.
function bar(id, done, doing, total, width, t) {
  const d = total > 0 ? Math.round((done * width) / total) : 0;
  const g = total > 0 ? Math.min(width - d, Math.ceil((doing * width) / total)) : 0;
  const slide = { duration: 450, easing: "ease-out" };
  return h_flex()
    .id(id)
    .flex_none()
    .w(width)
    .h(4)
    .rounded(2)
    .overflow_hidden()
    .bg(t.border)
    .child(div().id(`${id}-done`).h_full().w(d).bg(t.ansi2).transition("width", slide))
    .child(div().id(`${id}-doing`).h_full().w(g).bg(t.working).transition("width", slide));
}

export default class CairnDetail extends View {
  init(_props, cx) {
    this.d = null;
    this.picked = {}; // question index → option index, before sending
    this.freeQ = null; // question answered in your own words
    this.openStep = null; // manual step whose actions are open
    this.noting = null; // manual step whose note box is open
    this.asking = false; // a question for an agent aside, in "how it works"
    this.typing = false;
    // Sections folded by their id, the same on every chantier, kept across restarts.
    this.folded = new Set(Array.isArray(shared(FOLDED)) ? shared(FOLDED) : []);
    this.handle = cx.focus_handle();
    // Input state can only be made here or in a handler: one box of each kind
    // and language, shown under the question, step or view it is open for.
    const box = (placeholder) => {
      const s = InputState.new({ placeholder });
      s.on("focus", (_e, cx) => {
        this.typing = true;
        cx.notify();
      });
      s.on("blur", (_e, cx) => {
        this.typing = false;
        cx.notify();
      });
      return s;
    };
    this.boxes = {
      fr: {
        answer: box("Ta réponse, ou une question pour l'agent…"),
        report: box("Ta note, gardée ici jusqu'à l'envoi…"),
        ask: box("Ta question sur ce ticket…"),
        search: box("Chercher un chantier, une action, une commande…"),
        pick: box("Numéro ou clé du ticket (123, YAK-123), ou titre"),
        setting: box("Valeur"),
      },
      en: {
        answer: box("Your answer, or a question for the agent…"),
        report: box("Your note, kept here until you send it…"),
        ask: box("Your question about this ticket…"),
        search: box("Search a ticket, an action, a command…"),
        pick: box("Ticket number or key (123, YAK-123), or title"),
        setting: box("Value"),
      },
    };
    this.palSel = 0;
    this.editRow = null; // settings row being edited
    for (const lang of ["fr", "en"]) {
      const b = this.boxes[lang];
      b.answer.on("submit", (_e, cx) => this.sendFree(cx));
      b.ask.on("submit", (_e, cx) => this.sendAsk(cx));
      b.search.on("change", (_e, cx) => {
        this.palSel = 0;
        cx.notify();
      });
      b.search.on("submit", (_e, cx) => this.runPalette(cx));
      b.pick.on("submit", (_e, cx) => this.sendPick(cx));
      b.setting.on("submit", (_e, cx) => this.sendSetting(cx));
    }
    this.load(cx);
    cx.spawn(async (cx) => {
      for (;;) {
        try {
          await watchFolder(folder(DETAIL));
        } catch {
          return;
        }
        this.load(cx);
      }
    });
    if (props()?.help) return; // the keys window: no keyboard of its own
    cx.spawn(async (cx) => {
      for (;;) {
        const c = await nextCommand();
        if (c === "focus") this.handle.focus();
        else if (c.startsWith("key:")) this.key(c.slice(4), cx);
        cx.notify();
      }
    });
    cx.timer.every(15000, (cx) => this.load(cx));
  }

  load(cx) {
    cx.spawn(async (cx) => {
      const text = await readTextFile(DETAIL).catch(() => null);
      if (text === null) return;
      try {
        const d = JSON.parse(text);
        if (d.key !== this.d?.key) {
          this.picked = {};
          this.openStep = this.noting = this.freeQ = null;
        }
        if (d.view !== "how") this.asking = false;
        if (d.view !== "settings") this.editRow = null;
        const opened = d.palette && !this.d?.palette;
        this.d = d;
        if (opened) {
          this.box("search").set_value("");
          this.palSel = 0;
          this.box("search").focus();
        }
        this.pending = false;
      } catch {
        return;
      }
      cx.notify();
    });
  }

  fr() {
    return (this.d?.lang ?? "fr") !== "en";
  }

  saveFolded() {
    setShared(FOLDED, [...this.folded]);
  }

  box(kind) {
    return this.boxes[this.fr() ? "fr" : "en"][kind];
  }

  // openBox is the text box shown right now, if any: while one is open the
  // keyboard belongs to it, never to the shortcuts.
  openBox() {
    if (this.freeQ !== null) return this.box("answer");
    if (this.asking) return this.box("ask");
    if (this.noting !== null) return this.box("report");
    if (this.editRow !== null) return this.box("setting");
    return null;
  }

  // write opens a text box empty and gives it the keyboard.
  write(kind) {
    const b = this.box(kind);
    b.set_value("");
    b.focus();
  }

  // ask sends a request to the engine: cairn do KEY ACTION ARGS.
  ask(cx, action, ...args) {
    this.error = null;
    this.pending = true;
    const key = this.d?.key || "-";
    cx.spawn(async (cx) => {
      try {
        const r = await cairn("do", key, action, ...args);
        if (r.code !== 0) this.error = (r.stderr || r.stdout).trim();
      } catch (e) {
        this.error = String(e);
      }
      if (this.error) this.pending = false;
      cx.notify();
    });
    cx.notify();
  }

  // askFor acts on another chantier than the one shown.
  askFor(key, cx, action, ...args) {
    this.pending = true;
    cx.spawn(async (cx) => {
      const r = await cairn("do", key, action, ...args).catch((e) => ({ code: 1, stderr: String(e) }));
      if (r.code !== 0) {
        this.error = (r.stderr || r.stdout).trim();
        this.pending = false;
      }
      cx.notify();
    });
    cx.notify();
  }

  // found is ctrl+k's entries matching what is typed, as the TUI's matchWords.
  found() {
    const words = this.box("search").value().toLowerCase().split(/\s+/).filter(Boolean);
    return (this.d?.palette?.entries ?? []).map((e, index) => ({ ...e, index })).filter((e) => words.every((w) => e.label.toLowerCase().includes(w)));
  }

  runPalette(cx, index) {
    const list = this.found();
    const e = index !== undefined ? list.find((x) => x.index === index) : list[this.palSel];
    if (!e) return;
    this.handle.focus();
    this.askFor("-", cx, "palette-run", "--index", String(e.index));
  }

  sendPick(cx) {
    const box = this.box("pick");
    const text = box.value().trim();
    if (!text) return;
    box.set_value("");
    this.handle.focus();
    this.askFor("-", cx, "pick-type", "--text", text);
  }

  sendSetting(cx) {
    if (this.editRow === null) return;
    const row = this.editRow;
    const text = this.box("setting").value();
    this.editRow = null;
    this.handle.focus();
    this.askFor("-", cx, "settings-set", "--index", String(row), "--text", text);
  }

  // key does what the TUI's key does on the screen the engine is on; the few
  // that the panel draws itself are handled here.
  key(k, cx) {
    const d = this.d;
    if (!d) return;
    const view = d.view || "";
    if (d.palette) {
      if (k === "esc") return this.askFor("-", cx, "cancel");
      if (k === "enter") return this.runPalette(cx);
      if (k === "up" || k === "down") {
        const n = this.found().length;
        this.palSel = n ? (this.palSel + (k === "down" ? 1 : n - 1)) % n : 0;
        cx.notify();
      }
      return;
    }
    if (k === "/" || k === "ctrl+k") return this.askFor("-", cx, "palette", "--text", "");
    if (k === "?") return openHelp();
    if (d.overlay?.kind === "help") return this.askFor("-", cx, "cancel");
    if (view === "pick" && k !== "esc" && k !== "tab") {
      this.box("pick").focus();
      return;
    }
    if (view === "settings" && (k === "enter" || k === " ")) return;
    if (d.overlay && (k === "enter" || k === "esc" || d.overlay.buttons.some((b) => b.key === k))) return this.ask(cx, "overlay", k);
    if (k === "esc" && (this.freeQ !== null || this.asking || this.openStep !== null)) {
      this.freeQ = this.openStep = this.noting = null;
      this.asking = false;
      cx.notify();
      return;
    }
    if (view === "" && k === "o" && d.url) return open(d.url);
    if (view === "" && k === "e") {
      const q = (d.sections ?? []).find((s) => s.id === "questions")?.questions?.find((q) => !q.answered);
      if (q) {
        this.freeQ = q.index;
        this.write("answer");
        cx.notify();
      }
      return;
    }
    if (view === "how" && k === "e") {
      this.asking = d.how?.can_ask ?? false;
      if (this.asking) this.write("ask");
      cx.notify();
      return;
    }
    if (view === "comments" && k === "i") {
      for (const img of d.comments?.images ?? []) if (!img.broken && /^https?:/.test(img.url)) open(img.url);
      return;
    }
    this.ask(cx, "key", k);
  }

  sendFree(cx) {
    const box = this.box("answer");
    const text = box.value().trim();
    if (!text || this.freeQ === null) return;
    box.set_value("");
    const q = this.freeQ;
    this.freeQ = null;
    this.handle.focus();
    this.ask(cx, "answer", "--index", String(q), "--text", text);
  }

  sendAsk(cx) {
    const box = this.box("ask");
    const text = box.value().trim();
    if (!text) return;
    box.set_value("");
    this.asking = false;
    this.handle.focus();
    this.ask(cx, "ask", "--text", text);
  }

  onKey(e, cx) {
    if (this.typing && this.d?.palette && (e.key === "up" || e.key === "down" || e.key === "escape")) {
      cx.stop_propagation();
      return this.key(KEYS[e.key], cx);
    }
    if (this.typing) {
      if (e.key === "escape") {
        this.freeQ = this.noting = this.editRow = null;
        this.asking = false;
        this.handle.focus();
        cx.stop_propagation();
        cx.notify();
      }
      return;
    }
    // A box is open but lost the keyboard: give it back rather than run a
    // shortcut with what was meant as text. Esc still closes it.
    const open = this.openBox();
    if (open && e.key !== "escape") {
      open.focus();
      cx.stop_propagation();
      return;
    }
    const m = e.modifiers ?? {};
    if (m.platform || m.alt) return; // the app's own shortcuts
    let k = KEYS[e.key] ?? (e.key_char && e.key_char.length === 1 ? e.key_char : e.key);
    if (m.control && e.key.length === 1) k = "ctrl+" + e.key;
    if (!k || (k.length > 1 && !Object.values(KEYS).includes(k) && !k.startsWith("ctrl+"))) return;
    cx.stop_propagation();
    this.key(k, cx);
  }

  toneColor(tone, t) {
    return { warn: t.blocked, danger: t.ansi1, good: t.ansi2, accent: t.accent, dim: t.dim, muted: t.muted, line: t.muted }[tone] ?? t.muted;
  }

  // inline renders one paragraph: `code` in cyan, **bold**, [links](url),
  // word by word so it wraps like text.
  // inline draws one paragraph as one text element that wraps natively.
  // Drawing it word by word (one element each) made a plan thousands of
  // layout nodes, all laid out again at every frame of a scroll.
  inline(id, text, t, color, bold) {
    const re = /(`[^`]+`)|(\*\*[^*]+\*\*|__[^_]+__)|(\[[^\]]+\]\([^)\s]+\))/g;
    const base = div().min_w(0).text_color(color ?? t.foreground).when(Boolean(bold), (e) => e.font_semibold());
    if (!re.test(text)) return base.child(text);
    re.lastIndex = 0;
    const esc = (x) => x.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
    let html = "";
    let last = 0;
    for (const m of text.matchAll(re)) {
      html += esc(text.slice(last, m.index));
      if (m[1]) html += `<code>${esc(m[1].slice(1, -1))}</code>`;
      else if (m[2]) html += `<b>${esc(m[2].slice(2, -2))}</b>`;
      else {
        const [, label, url] = /^\[([^\]]+)\]\(([^)\s]+)\)$/.exec(m[3]);
        html += `<a href="${esc(url)}">${esc(label)}</a>`;
      }
      last = m.index + m[0].length;
    }
    html += esc(text.slice(last));
    if (bold) html = `<b>${html}</b>`;
    return base.child(TextView.html(id, `<p>${html}</p>`).on_link_click((url) => open(url)));
  }

  // md renders the markdown plans and comments are written in: headings,
  // lists, quotes, code blocks and tables, then each paragraph inline.
  md(id, text, t, color, bold) {
    const blocks = [];
    const lines = (text ?? "").replace(/\r/g, "").split("\n");
    let para = [];
    const flush = () => {
      if (para.length) blocks.push(this.inline(`${id}-p${blocks.length}`, para.join(" "), t, color, bold));
      para = [];
    };
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      if (/^\s*```/.test(line)) {
        flush();
        const code = [];
        for (i++; i < lines.length && !/^\s*```/.test(lines[i]); i++) code.push(lines[i]);
        blocks.push(v_flex().px(8).py(6).rounded(6).bg(t.raised).font_family(this.mono).text_size(11.5).text_color(t.ansi6).children(code.map((l) => div().child(l || " "))));
        continue;
      }
      if (/^\s*\|/.test(line)) {
        flush();
        blocks.push(div().font_family(this.mono).text_size(11.5).text_color(t.muted).child(line.trim()));
        continue;
      }
      const h = /^(#{1,6})\s+(.*)$/.exec(line);
      if (h) {
        flush();
        blocks.push(div().pt(blocks.length ? 8 : 0).text_size(h[1].length <= 1 ? 15 : h[1].length === 2 ? 14 : 13).child(this.inline(`${id}-h${i}`, h[2], t, t.foreground, true)));
        continue;
      }
      const li = /^(\s*)([-*+]|\d+[.)])\s+(?:\[([ xX~])\]\s+)?(.*)$/.exec(line);
      if (li) {
        flush();
        const depth = Math.floor(li[1].replace(/\t/g, "  ").length / 2);
        const bullet = li[3] !== undefined ? ({ x: "✓", X: "✓", "~": "◐" }[li[3]] ?? "○") : /\d/.test(li[2]) ? li[2] : ["•", "◦", "·"][Math.min(depth, 2)];
        blocks.push(
          h_flex()
            .pl(depth * 14)
            .gap(6)
            .items_start()
            .child(div().flex_none().min_w(10).text_color(li[3] === "x" || li[3] === "X" ? t.ansi2 : t.dim).child(bullet))
            .child(div().flex_1().min_w(0).child(this.inline(`${id}-li${i}`, li[4], t, color, bold))),
        );
        continue;
      }
      const q = /^>\s?(.*)$/.exec(line);
      if (q) {
        flush();
        blocks.push(div().pl(8).border_l(2).border_color(t.border).child(this.inline(`${id}-q${i}`, q[1], t, t.muted)));
        continue;
      }
      if (line.trim() === "") flush();
      else para.push(line.trim());
    }
    flush();
    return v_flex().min_w(0).gap(4).children(blocks);
  }

  button(id, label, { primary, enabled = true, tone, hint } = {}, onClick, t) {
    const bg = primary && enabled ? t.solid : t.raised;
    const fg = !enabled ? t.dim : primary ? t.solid_foreground : tone ? this.toneColor(tone, t) : t.foreground;
    return h_flex()
      .id(id)
      .h(28)
      .px(10)
      .gap(6)
      .flex_none()
      .items_center()
      .rounded(7)
      .border_1()
      .border_color(primary && enabled ? bg : t.border)
      .bg(bg)
      .text_size(12)
      .text_color(fg)
      .when(enabled, (e) => e.cursor_pointer().hover((s) => s.opacity(0.88)).on_click((_e, cx) => onClick(cx)))
      .when(Boolean(hint), (e) => e.child(div().font_family(this.mono).text_size(10.5).text_color(primary && enabled ? fg : t.dim).child(hint)))
      .child(label);
  }

  link(id, label, onClick, t, color) {
    return div()
      .id(id)
      .flex_none()
      .text_size(12)
      .text_color(color ?? t.accent)
      .cursor_pointer()
      .hover((s) => s.opacity(0.8))
      .on_click((_e, cx) => onClick(cx))
      .child(label);
  }

  items(id, list, t, indent = 0) {
    return v_flex()
      .gap(2)
      .children(
        (list ?? []).map((it, i) => {
          const pad = indent + (it.depth ?? 0) * 14;
          if (it.code) return div().pl(pad + 14).font_family(this.mono).text_size(11.5).text_color(t.muted).child(it.text);
          const bullet = it.image ? "▣" : it.plain ? "" : ["•", "◦", "·"][Math.min(it.depth ?? 0, 2)];
          const row = h_flex()
            .id(`${id}-${i}`)
            .pl(pad)
            .gap(6)
            .items_start()
            .when(Boolean(bullet), (e) => e.child(div().w(10).flex_none().text_color(it.image ? t.accent : t.dim).child(bullet)))
            .child(div().flex_1().min_w(0).child(this.md(`${id}-${i}-t`, it.text, t, it.image ? t.accent : t.muted)));
          if (!it.image) return row;
          if (it.gone) return v_flex().child(row).child(div().pl(pad + 16).text_size(11).text_color(t.dim).child(this.fr() ? "capture introuvable : le fichier a été supprimé" : "screenshot missing: the file was deleted"));
          return v_flex()
            .id(`${id}-${i}-img`)
            .gap(4)
            .rounded(6)
            .cursor_pointer()
            .hover((s) => s.bg(t.hover))
            .on_click(() => open(it.image))
            .child(row)
            .when(Boolean(it.thumb), (e) => e.child(div().pl(pad + 16).child(this.thumb(it, t))));
        }),
      );
  }

  // thumb shows a screenshot at its own shape, 260 wide at most; it reserves
  // exactly the room it paints, so the text below never runs under it.
  thumb(it, t) {
    let w = 260;
    let h = 160;
    if (it.thumb_w > 0 && it.thumb_h > 0) {
      w = Math.min(260, it.thumb_w);
      h = Math.round((w * it.thumb_h) / it.thumb_w);
    }
    return div().w(w).h(h).flex_none().overflow_hidden().rounded(6).border_1().border_color(t.border).child(image(it.thumb).w(w).h(h));
  }

  header(sec, t) {
    const foldable = Boolean(sec.id);
    const folded = foldable && this.folded.has(sec.id);
    return h_flex()
      .pt(18)
      .pb(6)
      .gap(8)
      .items_center()
      .when(foldable, (e) =>
        e
          .id(`fold-${sec.id}`)
          .cursor_pointer()
          .on_click((_e, cx) => {
            if (folded) this.folded.delete(sec.id);
            else this.folded.add(sec.id);
            this.saveFolded();
            cx.notify();
          })
          .child(div().w(10).flex_none().text_size(10).text_color(t.dim).child(folded ? "▸" : "▾")),
      )
      .child(div().text_size(11.5).font_semibold().text_color(t.dim).child(sec.title))
      .when(Boolean(sec.count), (e) => e.child(div().text_size(11).text_color(this.toneColor(sec.tone, t)).child(sec.count)))
      .when(sec.id === "tasks" && (sec.tasks ?? []).length > 0, (e) => {
        const ts = sec.tasks;
        return e.child(bar("tasks-bar", ts.filter((k) => k.state === "done").length, ts.filter((k) => k.state === "doing").length, ts.length, 120, t));
      })
      .child(div().flex_1())
      .when(Boolean(sec.hint), (e) => e.child(div().text_size(11).text_color(t.dim).truncate().child(sec.hint)));
  }

  icon(state, t) {
    const [glyph, color] = { done: ["✓", t.ansi2], doing: ["◐", t.working], ko: ["✗", t.ansi1], reported: ["↑", t.ansi1] }[state] ?? ["○", t.dim];
    return div().w(14).flex_none().text_color(color).child(glyph);
  }

  task(id, task, t, onClick, extra) {
    return v_flex()
      .id(id)
      .px(6)
      .py(3)
      .gap(3)
      .rounded(6)
      .when(Boolean(onClick), (e) => e.cursor_pointer().hover((s) => s.bg(t.hover)).on_click((_e, cx) => onClick(cx)))
      .child(h_flex().gap(6).items_start().child(this.icon(task.state, t)).child(div().flex_1().min_w(0).child(this.md(`${id}-t`, task.text, t, task.state === "done" ? t.muted : t.foreground))))
      .when((task.body ?? []).length > 0, (e) => e.child(this.items(`${id}-b`, task.body, t, 20)))
      .when(Boolean(task.reported), (e) => e.child(div().pl(20).text_size(12).text_color(t.ansi1).child((this.fr() ? "↳ signalé à l'agent : " : "↳ reported to the agent: ") + task.reported)))
      .when(Boolean(extra), (e) => e.child(extra));
  }

  inputRow(id, box, t, send, cancel, labels) {
    const fr = this.fr();
    const [ok, no] = labels ?? (fr ? ["Envoyer", "Annuler"] : ["Send", "Cancel"]);
    return h_flex()
      .gap(6)
      .child(div().flex_1().min_w(0).h(28).px(8).flex().items_center().rounded(7).border_1().border_color(t.accent).child(Input.new(box).h_full().text_size(12)))
      .child(this.button(`${id}-send`, ok, { primary: true }, send, t))
      .child(this.button(`${id}-cancel`, no, {}, cancel, t));
  }

  question(q, t) {
    const fr = this.fr();
    const id = `q-${q.index}`;
    if (q.answered)
      return v_flex()
        .gap(3)
        .child(h_flex().gap(6).child(div().w(14).text_color(t.ansi2).child("✓")).child(div().flex_1().min_w(0).child(this.md(`${id}-t`, q.text, t, t.muted))))
        .child(div().pl(20).text_size(12).text_color(t.ansi2).child((fr ? "↳ envoyé à l'agent : " : "↳ sent to the agent: ") + q.answered));
    const picked = this.picked[q.index] ?? (q.options ?? []).findIndex((o) => o.recommended);
    const writing = this.freeQ === q.index;
    return v_flex()
      .gap(6)
      .child(h_flex().gap(6).items_start().child(div().w(14).flex_none().text_color(t.blocked).font_bold().child("?")).child(div().flex_1().min_w(0).child(this.md(`${id}-t`, q.text, t, t.foreground, true))))
      .when((q.body ?? []).length > 0, (e) => e.child(this.items(`${id}-b`, q.body, t, 20)))
      .children(
        (q.options ?? []).map((o, j) =>
          h_flex()
            .id(`${id}-o${j}`)
            .ml(20)
            .px(8)
            .py(5)
            .gap(8)
            .items_start()
            .rounded(7)
            .border_1()
            .border_color(picked === j ? t.accent : t.border)
            .when(picked === j, (e) => e.bg(t.selected))
            .cursor_pointer()
            .hover((s) => s.bg(t.hover))
            .on_click((_e, cx) => {
              this.picked[q.index] = j;
              cx.notify();
            })
            .child(div().flex_none().font_family(this.mono).text_size(11.5).text_color(t.dim).child(`(${o.key})`))
            .child(div().flex_1().min_w(0).child(this.md(`${id}-o${j}-t`, o.text, t)))
            .when(o.recommended, (e) => e.child(div().flex_none().text_size(11).text_color(t.ansi2).child(fr ? "★ recommandé" : "★ recommended"))),
        ),
      )
      .when(Boolean(q.recommendation), (e) => e.child(div().pl(20).child(this.md(`${id}-r`, "★ " + q.recommendation, t, t.muted))))
      .child(
        h_flex()
          .ml(20)
          .gap(10)
          .items_center()
          .when((q.options ?? []).length > 0, (e) =>
            e.child(this.button(`${id}-send`, fr ? "Envoyer le choix" : "Send the choice", { primary: true, enabled: picked >= 0 }, (cx) => this.ask(cx, "answer", "--index", String(q.index), "--option", String(picked)), t)),
          )
          .when(!writing, (e) =>
            e.child(
              this.link(`${id}-write`, fr ? "✎ Répondre dans tes mots" : "✎ Answer in your words", (cx) => {
                this.freeQ = q.index;
                this.write("answer");
                cx.notify();
              }, t, t.dim),
            ),
          ),
      )
      .when(writing, (e) =>
        e.child(
          div().ml(20).child(
            this.inputRow(`${id}-free`, this.box("answer"), t, (cx) => this.sendFree(cx), (cx) => {
              this.freeQ = null;
              this.handle.focus();
              cx.notify();
            }),
          ),
        ),
      );
  }

  // manualStep draws a step of the manual test as the TUI does: its verdict
  // (○ ✓ ✗ ↑) and number, its note not sent yet, and on a click its actions.
  // Nothing reaches the agent but « envoyer » and « tout envoyer ».
  manualStep(k, sec, t) {
    const fr = this.fr();
    const i = String(k.index);
    const open = this.openStep === k.index;
    const noting = this.noting === k.index;
    const done = k.state === "done";
    const ko = k.state === "ko";
    const report = this.box("report");
    const note = (cx) => {
      this.noting = k.index;
      report.set_value(k.note ?? "");
      report.focus();
      cx.notify();
    };
    const close = () => {
      this.openStep = this.noting = null;
      this.handle.focus();
    };
    const act = (id, label, tone, onClick) => this.button(`${id}-${i}`, label, { tone }, onClick, t);
    const actions = h_flex()
      .flex_wrap()
      .gap(6)
      .when(!done, (e) => e.child(act("ok", fr ? "✓ ça marche" : "✓ it works", "good", (cx) => {
        close();
        this.ask(cx, "manual-ok", "--index", i);
      })))
      .when(!ko, (e) => e.child(act("ko", fr ? "✗ ça ne marche pas" : "✗ it does not work", "danger", (cx) => {
        this.ask(cx, "manual-ko", "--index", i);
        note(cx);
      })))
      .when(done || ko, (e) => e.child(act("reset", fr ? "↺ pas encore testé" : "↺ not tested yet", "muted", (cx) => {
        close();
        this.ask(cx, "manual-reset", "--index", i);
      })))
      .child(act("note", k.note ? (fr ? "✎ modifier la note" : "✎ edit the note") : fr ? "✎ laisser une note" : "✎ leave a note", "warn", note))
      .when(Boolean(k.pending), (e) =>
        e.child(act("send", sec.review ? (fr ? "✎ noter sous l'étape" : "✎ note under the step") : fr ? "↑ envoyer cette étape" : "↑ send this step", "accent", (cx) => {
          close();
          this.ask(cx, "manual-send", "--index", i);
        })),
      );
    const box = this.inputRow(`note-${i}`, report, t, (cx) => {
      const text = report.value().trim();
      this.noting = null;
      this.handle.focus();
      this.ask(cx, "manual-note", "--index", i, "--text", text);
    }, (cx) => {
      this.noting = null;
      this.handle.focus();
      cx.notify();
    }, fr ? ["Garder la note", "Fermer"] : ["Keep the note", "Close"]);
    return v_flex()
      .id(`manual-${i}`)
      .px(6)
      .py(3)
      .gap(4)
      .rounded(6)
      .when(open, (e) => e.bg(t.hover))
      .child(
        h_flex()
          .id(`manual-${i}-head`)
          .gap(6)
          .items_start()
          .cursor_pointer()
          .on_click((_e, cx) => {
            this.openStep = open ? null : k.index;
            if (open) close();
            cx.notify();
          })
          .child(this.icon(k.state, t))
          .child(div().w(20).flex_none().font_family(this.mono).text_size(11.5).text_color(open ? t.accent : t.dim).child(`${k.index + 1}.`))
          .child(div().flex_1().min_w(0).child(this.md(`manual-${i}-t`, k.text, t, done ? t.muted : t.foreground))),
      )
      .when((k.body ?? []).length > 0, (e) => e.child(this.items(`manual-${i}-b`, k.body, t, 40)))
      .when(Boolean(k.note) && !noting, (e) =>
        e.child(
          h_flex()
            .pl(40)
            .gap(6)
            .text_size(12)
            .child(div().text_color(ko ? t.ansi1 : t.blocked).child("✎ " + k.note))
            .child(div().text_color(t.dim).child(fr ? "· pas encore envoyée" : "· not sent yet")),
        ),
      )
      .when(Boolean(k.reported) && !k.pending, (e) => e.child(div().pl(40).text_size(12).text_color(t.muted).child((fr ? "↳ envoyé à l'agent : " : "↳ sent to the agent: ") + k.reported)))
      .when(open && !noting, (e) => e.child(div().pl(40).child(actions)))
      .when(noting, (e) => e.child(div().pl(40).child(box)));
  }

  section(sec, t) {
    const fr = this.fr();
    const kids = [];
    if (sec.questions) kids.push(...sec.questions.map((q) => this.question(q, t)));
    else if (sec.id === "side") kids.push(...(sec.tasks ?? []).map((k) => this.task(`side-${k.index}`, k, t, (cx) => this.ask(cx, "side", "--index", String(k.index)))));
    else if (sec.id === "manual") {
      kids.push(...(sec.setup ?? []).map((l, i) => h_flex().gap(6).child(div().w(14).text_color(t.dim).child("·")).child(div().flex_1().min_w(0).child(this.md(`setup-${i}`, l, t, t.muted)))));
      for (const k of sec.tasks ?? []) kids.push(this.manualStep(k, sec, t));
      if (sec.pending > 0) {
        const [label, hint] = sec.review
          ? [fr ? `✎ Tout noter sous les étapes (${sec.pending})` : `✎ Note it all under the steps (${sec.pending})`, fr ? "pour ta relecture" : "for your review"]
          : [fr ? `↑ Tout envoyer à l'agent (${sec.pending})` : `↑ Send it all to the agent (${sec.pending})`, fr ? "un seul message, avec tes notes" : "one message, with your notes"];
        kids.push(
          h_flex()
            .pt(4)
            .gap(10)
            .items_center()
            .child(this.button("manual-sendall", label, { primary: true }, (cx) => {
              this.openStep = this.noting = null;
              this.ask(cx, "manual-sendall");
            }, t))
            .child(div().text_size(11.5).text_color(t.dim).child(hint)),
        );
      }
    } else if (sec.tasks) kids.push(...sec.tasks.map((k) => this.task(`${sec.id}-${k.index}`, k, t)));
    else if (sec.id === "goal") kids.push(this.md("goal", sec.text, t));
    else if (sec.id === "review" && sec.text) kids.push(this.md("review", sec.text, t));
    else if (sec.id === "how") {
      if (sec.text) {
        const intro = sec.text.split(/\n#+ /)[0];
        const mechs = [...sec.text.matchAll(/^#+\s+(.+)$/gm)].map((m) => m[1]);
        kids.push(this.md("how-intro", intro, t, t.muted));
        if (mechs.length) kids.push(div().text_size(12).text_color(t.dim).child(mechs.join(" · ")));
      } else kids.push(div().text_size(12).text_color(t.muted).child((sec.lines ?? []).join(" ")));
      kids.push(h_flex().pt(2).child(this.link("how-open", sec.text ? (fr ? "› Tout lire" : "› Read it all") : fr ? "› Demander l'explication" : "› Ask for it", (cx) => this.key("i", cx), t)));
    } else if (sec.id === "approach") kids.push(this.items("approach", sec.items, t));
    else if (sec.id === "proofs") kids.push(this.items("proofs", sec.items, t));
    else if (sec.code) {
      const c = sec.code;
      const summary = c.reading
        ? fr ? "lecture…" : "reading…"
        : c.error || (c.ahead > 0 ? `${c.ahead} commit${c.ahead > 1 ? "s" : ""} · ${c.files} ${fr ? "fichier" : "file"}${c.files > 1 ? "s" : ""}` : fr ? "aucun commit sur la branche" : "no commit on the branch");
      kids.push(
        h_flex()
          .gap(6)
          .child(div().child(summary))
          .when(c.ahead > 0, (e) => e.child(div().text_color(t.ansi2).child(`+${c.added}`)).child(div().text_color(t.ansi1).child(`−${c.removed}`)))
          .when(c.uncommitted > 0 && !c.main, (e) => e.child(div().text_color(t.blocked).child(`· ${c.uncommitted} ${fr ? "non commité(s)" : "uncommitted"}`))),
      );
      if (c.last) kids.push(div().text_color(t.muted).truncate().child((fr ? "dernier : " : "last: ") + c.last));
      kids.push(div().font_family(this.mono).text_size(11.5).text_color(t.dim).truncate().child(c.branch));
      kids.push(div().font_family(this.mono).text_size(11.5).text_color(t.dim).truncate().child(c.folder));
      kids.push(h_flex().pt(2).child(this.link("diff", fr ? "› Relire le diff" : "› Review the diff", (cx) => this.key("d", cx), t)));
    } else if (sec.pr) {
      const p = sec.pr;
      const failing = (p.failed ?? []).length > 0;
      kids.push(
        h_flex()
          .gap(8)
          .child(this.link("pr-link", `#${p.number} ↗`, () => open(p.url), t))
          .child(div().flex_1().min_w(0).truncate().text_color(t.muted).child(p.line || p.error || p.state)),
      );
      if ((p.checks ?? []).length > 0) {
        kids.push(div().pt(2).text_size(11.5).text_color(p.ready ? t.ansi2 : t.dim).child(p.ready ? (fr ? "Prêt à merger" : "Ready to merge") : fr ? "Pas encore prêt à merger" : "Not ready to merge yet"));
        for (const k of p.checks) {
          const broken = !k.ok && k.label === "CI" && failing;
          kids.push(
            h_flex()
              .gap(6)
              .child(div().w(14).text_color(k.ok ? t.ansi2 : broken ? t.ansi1 : t.dim).child(k.ok ? "✓" : broken ? "✗" : "○"))
              .child(div().text_color(k.ok ? t.foreground : t.muted).child(broken ? `${k.label} · ${p.failed.join(", ")}` : k.label)),
          );
        }
      }
      kids.push(
        h_flex()
          .pt(4)
          .gap(6)
          .when(failing, (e) => e.child(this.button("fix-ci", fr ? "Corriger la CI" : "Fix CI", { tone: "danger", hint: "f" }, (cx) => this.key("f", cx), t)))
          .child(this.button("comments", fr ? "Commentaires et images" : "Comments and images", { hint: "c" }, (cx) => this.key("c", cx), t)),
      );
    } else if (sec.lines) kids.push(v_flex().font_family(this.mono).text_size(11.5).text_color(t.muted).children(sec.lines.map((l) => div().child(l || " "))));
    else if (sec.hint) return div().pt(14).text_size(12).text_color(this.toneColor(sec.tone, t)).child(`${sec.title} : ${sec.hint}`);
    return v_flex()
      .child(sec.title ? this.header(sec, t) : div().pt(14))
      .when(!(sec.title && sec.id && this.folded.has(sec.id)), (e) => e.child(v_flex().gap(4).children(kids)));
  }

  card(c, t) {
    const color = this.toneColor(c.tone, t);
    return v_flex()
      .mt(12)
      .p(12)
      .gap(6)
      .rounded(9)
      .bg(t.raised)
      .border_1()
      .border_color(t.border)
      .child(h_flex().gap(8).items_center().child(div().flex_1().min_w(0).font_semibold().text_color(color).child(c.title)).when(Boolean(c.since), (e) => e.child(div().flex_none().text_size(11).text_color(t.dim).child(c.since))))
      .when(Boolean(c.sub), (e) => e.child(div().text_size(12).text_color(t.muted).child(c.sub)))
      .when((c.actions ?? []).length > 0, (e) =>
        e.child(
          h_flex()
            .pt(4)
            .gap(6)
            .flex_wrap()
            .children(c.actions.map((b, i) => this.button(`card-${b.key}`, b.label, { primary: c.primary && i === 0, enabled: b.enabled, hint: b.key === "enter" ? "↵" : b.key }, (cx) => this.key(b.key, cx), t))),
        ),
      );
  }

  overlay(o, t) {
    return v_flex()
      .mt(12)
      .p(12)
      .gap(3)
      .rounded(9)
      .bg(t.popover)
      .border_1()
      .border_color(t.accent)
      .children(
        o.lines.map((l, i) =>
          div()
            .text_size(o.kind === "help" ? 11.5 : 12)
            .when(o.kind === "help", (e) => e.font_family(this.mono))
            .text_color(i === 0 ? t.foreground : t.muted)
            .when(i === 0, (e) => e.font_semibold())
            .child(l || " "),
        ),
      )
      .child(
        h_flex()
          .pt(6)
          .gap(6)
          .flex_wrap()
          .children(o.buttons.map((b, i) => this.button(`ov-${b.key}`, b.label, { primary: i === 0 }, (cx) => this.ask(cx, "overlay", b.key), t)))
          .when(o.kind === "help", (e) => e.child(this.button("ov-close", this.fr() ? "Fermer" : "Close", { hint: "esc" }, (cx) => this.askFor("-", cx, "cancel"), t))),
      );
  }

  // The chantier: what it waits for, where it stands, its sections.
  home(d, t) {
    const fr = this.fr();
    if (d.other) return this.other(d.other, t);
    if (!d.key) return [div().pt(16).text_color(t.dim).child(fr ? "Choisis un chantier dans la barre latérale." : "Pick a chantier in the sidebar.")];
    const kids = [];
    kids.push(
      h_flex()
        .pt(10)
        .gap(8)
        .items_center()
        .when(Boolean(d.meta), (e) => e.child(div().flex_1().min_w(0).truncate().text_size(12).text_color(t.muted).child(d.meta)))
        .when(Boolean(d.url), (e) => e.child(this.link("ticket", "Ticket ↗", () => open(d.url), t, t.dim))),
    );
    if (d.overlay && d.overlay.kind !== "help") kids.push(this.overlay(d.overlay, t));
    if (d.card) kids.push(this.card(d.card, t));
    kids.push(
      h_flex()
        .pt(14)
        .gap(6)
        .items_center()
        .flex_wrap()
        .children(
          (d.flow ?? []).flatMap((s, i) => {
            const color = s.state === "done" ? t.ansi2 : s.state === "current" ? t.accent : t.dim;
            const label = s.state === "done" ? `${s.label} ✓` : s.state === "current" ? `${s.label} ●` : s.label;
            const pill = div().text_size(12).text_color(color).when(s.state === "current", (e) => e.font_semibold()).child(label);
            return i ? [div().text_size(12).text_color(t.dim).child("→"), pill] : [pill];
          }),
        ),
    );
    for (const r of d.status ?? [])
      kids.push(
        h_flex()
          .pt(4)
          .gap(8)
          .items_start()
          .text_size(12)
          .child(div().w(42).flex_none().text_color(t.dim).child(r.label))
          .child(div().flex_1().min_w(0).text_color(this.toneColor(r.tone, t)).child(r.note ? `${r.text} — ${r.note}` : r.text)),
      );
    if (d.no_plan) kids.push(div().pt(10).text_size(12).text_color(t.muted).child(fr ? "Pas de plan cairn pour ce chantier : seuls le code et la PR sont suivis." : "No cairn plan for this ticket: only the code and the PR are tracked."));
    for (const s of d.sections ?? []) kids.push(this.section(s, t));
    const live = new Map(agents().map((a) => [a.address, a.status]));
    const list = (d.agents ?? []).map((a) => ({ ...a, status: live.get(a.pane) ?? a.status }));
    if (list.length) {
      kids.push(this.header({ title: "Agents", hint: fr ? "clic pour y aller" : "click to go there" }, t));
      for (const a of list)
        kids.push(
          h_flex()
            .id(`agent-${a.pane}`)
            .px(6)
            .h(28)
            .gap(8)
            .items_center()
            .rounded(6)
            .cursor_pointer()
            .hover((s) => s.bg(t.hover))
            .on_click(() => run("pane.focus", { terminal: a.pane }))
            .child(div().size(7).rounded(4).bg({ working: t.working, blocked: t.blocked, done: t.done }[a.status] ?? t.idle))
            .child(div().font_semibold().child(a.name))
            .child(div().text_color(t.muted).child(a.status)),
        );
    }
    if (d.plan) kids.push(div().pt(18).text_size(11).text_color(t.dim).truncate().child((fr ? "plan : " : "plan: ") + d.plan));
    if (d.lint > 0) kids.push(div().text_size(11).text_color(t.blocked).child(fr ? `⚠ ${d.lint} point(s) de forme dans le plan` : `⚠ ${d.lint} formatting issue(s) in the plan`));
    return kids;
  }

  // An agent on no known ticket: attach it to one.
  other(o, t) {
    const fr = this.fr();
    return [
      h_flex().pt(12).gap(8).items_center().child(div().font_semibold().child(o.name)).child(div().text_color(t.muted).child(o.status)),
      div().pt(4).text_size(12).text_color(t.muted).child(o.title),
      div().text_size(11.5).font_family(this.mono).text_color(t.dim).child(o.dir),
      div().pt(8).text_size(12).text_color(t.muted).child(fr ? "Cet agent ne travaille sur aucun ticket connu." : "This agent works on no known ticket."),
      h_flex().pt(6).child(this.button("go-other", fr ? "Aller à l'agent" : "Go to the agent", { hint: "↵" }, () => run("pane.focus", { terminal: o.pane }), t)),
      this.header({ title: fr ? "Rattacher à un chantier" : "Attach to a ticket", hint: fr ? "l'agent prend le nom du ticket" : "the agent takes the ticket's name" }, t),
      ...o.targets.map((k) => h_flex().child(this.link(`attach-${k}`, `› ${k}`, (cx) => this.ask(cx, "attach", k), t))),
    ];
  }

  how(d, t) {
    const h = d.how;
    const fr = this.fr();
    if (!h) return [div().pt(16).text_color(t.dim).child(fr ? "Pas de plan cairn pour ce chantier." : "No cairn plan for this ticket.")];
    const kids = [];
    if (h.note) kids.push(div().pt(12).text_size(12).text_color(t.muted).child(h.note));
    if (this.asking)
      kids.push(
        v_flex()
          .pt(12)
          .gap(6)
          .child(div().text_size(12).text_color(t.muted).child(fr ? "Un agent à part lit le code et te répond, sans toucher au chantier." : "An agent aside reads the code and answers, without touching the ticket."))
          .child(
            this.inputRow("ask", this.box("ask"), t, (cx) => this.sendAsk(cx), (cx) => {
              this.asking = false;
              this.handle.focus();
              cx.notify();
            }),
          ),
      );
    if (h.markdown) kids.push(div().pt(12).child(this.md(`how-${h.key}`, h.markdown, t)));
    return kids;
  }

  comments(d, t) {
    const c = d.comments;
    const fr = this.fr();
    if (!c || c.loading) return [div().pt(16).text_color(t.dim).child(fr ? "Chargement de la conversation…" : "Loading the conversation…")];
    if (c.error) return [div().pt(16).text_color(t.ansi1).child(c.error)];
    const images = new Map(c.images.map((i) => [i.n, i]));
    const withLinks = (body) =>
      body.replace(/\[image (\d+)\]/g, (_s, n) => {
        const img = images.get(Number(n));
        if (!img || img.broken || !/^https?:/.test(img.url)) return fr ? `[image ${n} : lien cassé]` : `[image ${n}: broken link]`;
        return `[🖼 image ${n}](${img.url})`;
      });
    const kids = [];
    for (const e of c.entries) {
      let body = withLinks(e.body);
      if (e.bot && !c.show_bots) {
        const lines = body.split("\n");
        if (lines.length > 8) body = lines.slice(0, 8).join("\n") + `\n\n*… ${lines.length - 8} ${fr ? "lignes de bot masquées" : "bot lines hidden"}*`;
      }
      const kind =
        e.state === "APPROVED"
          ? [fr ? "review approuvée" : "review approved", t.ansi2]
          : e.state === "CHANGES_REQUESTED"
            ? [fr ? "changements demandés" : "changes requested", t.ansi1]
            : e.kind === "inline"
              ? [e.where, t.working]
              : [e.kind, t.dim];
      kids.push(
        v_flex()
          .mt(12)
          .p(10)
          .gap(6)
          .rounded(9)
          .border_1()
          .border_color(e.new ? t.accent : t.border)
          .child(
            h_flex()
              .gap(8)
              .items_center()
              .text_size(12)
              .when(e.new, (x) => x.child(div().text_color(t.accent).child("●")))
              .child(div().font_semibold().text_color(e.bot ? t.muted : t.foreground).child(e.bot ? `${e.author} (bot)` : e.author))
              .child(div().text_color(kind[1]).truncate().child(kind[0]))
              .child(div().text_color(t.dim).child(e.ago))
              .child(div().flex_1())
              .when(e.kind !== "description", (x) => x.child(this.link(`send-${e.index}`, "→ agent", (cx) => this.ask(cx, "comment", "--index", String(e.index)), t))),
          )
          .child(this.md(`entry-${e.index}`, body, t, e.bot ? t.muted : t.foreground)),
      );
    }
    return kids;
  }

  pick(d, t) {
    const p = d.pick;
    const fr = this.fr();
    if (!p) return [];
    const kids = [];
    // Tickets to start, or someone else's pull requests to review.
    kids.push(
      h_flex()
        .pt(12)
        .gap(6)
        .child(this.button("tab-tickets", fr ? "Tickets" : "Tickets", { primary: !p.reviews }, (cx) => this.askFor("-", cx, "pick-reviews", "--text", "off"), t))
        .child(this.button("tab-reviews", fr ? "Relectures" : "Reviews", { primary: Boolean(p.reviews) }, (cx) => this.askFor("-", cx, "pick-reviews", "--text", "on"), t)),
    );
    if (p.projects.length > 1)
      kids.push(
        h_flex()
          .pt(12)
          .gap(6)
          .flex_wrap()
          .children(p.projects.map((name, i) => this.button(`proj-${i}`, name, { primary: i === p.project }, (cx) => this.askFor("-", cx, "pick-project", "--index", String(i)), t))),
      );
    if (p.reviews) return kids.concat(this.pickReviews(p, t));
    kids.push(
      div()
        .pt(12)
        .text_size(12)
        .text_color(t.muted)
        .child(
          p.creates
            ? fr ? `Tracker local (${p.tracker}) : tape le titre du nouveau ticket.` : `Local tracker (${p.tracker}): type the new ticket's title.`
            : fr ? `Tickets libres de ${p.tracker}, les plus prioritaires d'abord. Un clic le prend et lance son plan.` : `Free tickets of ${p.tracker}, most urgent first. A click takes it and starts its plan.`,
        ),
    );
    kids.push(
      h_flex()
        .pt(8)
        .gap(6)
        .child(div().flex_1().min_w(0).h(30).px(8).flex().items_center().rounded(7).border_1().border_color(t.accent).child(Input.new(this.box("pick")).h_full().text_size(12.5)))
        .child(this.button("pick-go", p.creates ? (fr ? "Créer" : "Create") : fr ? "Prendre" : "Take", { primary: true }, (cx) => this.sendPick(cx), t)),
    );
    if (p.error) kids.push(div().pt(10).text_size(12).text_color(t.ansi1).child(p.error));
    if (p.loading) kids.push(div().pt(12).text_color(t.dim).child(fr ? "Chargement des tickets…" : "Loading the tickets…"));
    else if (!p.creates && !p.issues.length) kids.push(div().pt(12).text_color(t.dim).child(fr ? "Aucun ticket libre." : "No free ticket."));
    kids.push(
      v_flex()
        .pt(8)
        .gap(2)
        .children(
          p.issues.map((is, i) =>
            h_flex()
              .id(`issue-${i}`)
              .px(8)
              .py(6)
              .gap(8)
              .items_start()
              .rounded(7)
              .cursor_pointer()
              .hover((s) => s.bg(t.hover))
              .on_click((_e, cx) => this.askFor("-", cx, "pick-take", "--index", String(i)))
              .child(div().flex_none().font_family(this.mono).text_size(12).text_color(t.accent).child(is.key))
              .child(div().flex_1().min_w(0).child(this.inline(`issue-${i}-t`, is.title, t)))
              .child(div().flex_none().text_size(11).text_color(t.dim).child([is.priority, is.estimate].filter(Boolean).join(" · ")))
              .when(Boolean(is.url), (e) => e.child(this.link(`issue-${i}-url`, "↗", () => open(is.url), t, t.dim))),
          ),
        ),
    );
    return kids;
  }

  // The "Relectures" tab: the open PRs that are not yours, those that ask
  // for your review first. A click starts a review chantier.
  pickReviews(p, t) {
    const fr = this.fr();
    const kids = [
      div()
        .pt(12)
        .text_size(12)
        .text_color(t.muted)
        .child(
          fr
            ? "PR ouvertes des autres, celles qui demandent ta review d'abord. Un clic lance la relecture : worktree sur le dernier commit, agent qui écrit un brouillon. Rien ne part sur GitHub avant ta validation."
            : "Others' open PRs, those asking for your review first. A click starts the review: worktree on the last commit, an agent that writes a draft. Nothing goes to GitHub before you approve.",
        ),
    ];
    if (p.error) kids.push(div().pt(10).text_size(12).text_color(t.ansi1).child(p.error));
    if (p.loading) kids.push(div().pt(12).text_color(t.dim).child(fr ? "Chargement des PR…" : "Loading the PRs…"));
    else if (!p.issues.length) kids.push(div().pt(12).text_color(t.dim).child(fr ? "Aucune PR à relire." : "No PR to review."));
    kids.push(
      v_flex()
        .pt(8)
        .gap(2)
        .children(
          p.issues.map((is, i) =>
            h_flex()
              .id(`pr-${i}`)
              .px(8)
              .py(6)
              .gap(8)
              .items_start()
              .rounded(7)
              .cursor_pointer()
              .hover((s) => s.bg(t.hover))
              .on_click((_e, cx) => this.askFor("-", cx, "pick-take", "--index", String(i)))
              .child(div().flex_none().font_family(this.mono).text_size(12).text_color(t.accent).child(is.key))
              .child(div().flex_1().min_w(0).child(this.inline(`pr-${i}-t`, is.title, t)))
              .child(div().flex_none().text_size(11).text_color(t.dim).child(is.status ?? ""))
              .when(Boolean(is.url), (e) => e.child(this.link(`pr-${i}-url`, "↗", () => open(is.url), t, t.dim))),
          ),
        ),
    );
    return kids;
  }

  settings(d, t) {
    const fr = this.fr();
    const kids = [];
    for (const r of d.settings ?? []) {
      if (r.kind === "header") {
        kids.push(div().pt(18).pb(4).text_size(11.5).font_semibold().text_color(t.dim).child(r.label));
        continue;
      }
      if (this.editRow === r.index) {
        kids.push(
          v_flex()
            .px(8)
            .py(6)
            .gap(6)
            .rounded(7)
            .bg(t.raised)
            .child(div().text_size(12).text_color(t.muted).child(r.label))
            .child(
              this.inputRow(`set-${r.index}`, this.box("setting"), t, (cx) => this.sendSetting(cx), (cx) => {
                this.editRow = null;
                cx.notify();
              }),
            )
            .when(Boolean(r.hint), (e) => e.child(div().text_size(11).text_color(t.dim).child(r.hint))),
        );
        continue;
      }
      if (r.kind === "delete" || r.kind === "add") {
        const label = r.kind === "delete" ? (r.confirm ? (fr ? "Cliquer encore pour retirer ce projet" : "Click again to remove this project") : r.label) : r.label;
        kids.push(
          h_flex()
            .pt(4)
            .child(
              this.button(`set-${r.index}`, label, { tone: r.kind === "delete" ? "danger" : undefined }, (cx) => {
                if (r.kind === "add") {
                  this.editRow = r.index;
                  this.box("setting").set_value("");
                  this.box("setting").focus();
                  return cx.notify();
                }
                this.askFor("-", cx, "settings-do", "--index", String(r.index));
              }, t),
            ),
        );
        continue;
      }
      kids.push(
        h_flex()
          .id(`set-${r.index}`)
          .px(8)
          .py(5)
          .gap(10)
          .items_start()
          .rounded(7)
          .cursor_pointer()
          .hover((s) => s.bg(t.hover))
          .tooltip(r.hint || r.label)
          .on_click((_e, cx) => {
            if (r.kind === "cycle") return this.askFor("-", cx, "settings-do", "--index", String(r.index));
            this.editRow = r.index;
            this.box("setting").set_value(r.raw ?? "");
            this.box("setting").focus();
            cx.notify();
          })
          .child(div().w(150).flex_none().text_size(12).text_color(t.muted).child(r.label))
          .child(div().flex_1().min_w(0).truncate().text_size(12.5).text_color(r.default ? t.dim : t.foreground).child(r.value || "—"))
          .child(div().flex_none().text_size(11).text_color(t.dim).child(r.kind === "cycle" ? "⇄" : "✎")),
      );
    }
    return kids;
  }

  board(d, t) {
    const kids = [];
    for (const col of d.board ?? []) {
      kids.push(
        h_flex()
          .pt(16)
          .pb(4)
          .gap(8)
          .child(div().text_size(11.5).font_semibold().text_color(t.dim).child(col.phase))
          .child(div().text_size(11).text_color(t.dim).child(String(col.cards.length))),
      );
      for (const c of col.cards)
        kids.push(
          v_flex()
            .id(`card-${c.key}`)
            .mb(4)
            .p(8)
            .gap(3)
            .rounded(8)
            .border_1()
            .border_color(c.waiting ? t.blocked : t.border)
            .cursor_pointer()
            .hover((s) => s.bg(t.hover))
            .on_click((_e, cx) => this.askFor(c.key, cx, "select"))
            .child(
              h_flex()
                .gap(8)
                .child(div().flex_none().font_family(this.mono).text_size(12).text_color(t.accent).child(c.key))
                .child(div().flex_1().min_w(0).truncate().child(c.title))
                .when(Boolean(c.tasks), (e) => e.child(div().flex_none().text_size(11).text_color(t.dim).child(c.tasks))),
            )
            .when(Boolean(c.waiting), (e) => e.child(div().text_size(12).text_color(t.blocked).truncate().child(`⚠ ${c.waiting}`))),
        );
    }
    return kids;
  }

  palette(d, t) {
    const fr = this.fr();
    const list = this.found().slice(0, 40);
    const sel = Math.min(this.palSel, Math.max(0, list.length - 1));
    return v_flex()
      .mt(12)
      .p(10)
      .gap(6)
      .rounded(9)
      .bg(t.popover)
      .border_1()
      .border_color(t.accent)
      .child(div().h(30).px(8).flex().items_center().rounded(7).border_1().border_color(t.border).child(Input.new(this.box("search")).h_full().text_size(13)))
      .child(
        v_flex()
          .gap(1)
          .children(
            list.map((e, i) =>
              h_flex()
                .id(`pal-${e.index}`)
                .px(8)
                .h(28)
                .gap(8)
                .items_center()
                .rounded(6)
                .when(i === sel, (x) => x.bg(t.selected))
                .cursor_pointer()
                .hover((s) => s.bg(t.hover))
                .on_click((_e, cx) => this.runPalette(cx, e.index))
                .child(div().w(14).flex_none().text_color(e.icon === "⚠" ? t.blocked : e.icon === "✓" ? t.ansi2 : t.dim).child(e.icon))
                .child(div().flex_1().min_w(0).truncate().child(e.label))
                .when(Boolean(e.hint), (x) => x.child(div().flex_none().font_family(this.mono).text_size(11).text_color(t.dim).child(e.hint))),
            ),
          ),
      )
      .when(!list.length, (e) => e.child(div().px(8).text_size(12).text_color(t.dim).child(fr ? "Rien ne correspond." : "Nothing matches.")))
      .child(div().px(8).text_size(11).text_color(t.dim).child(fr ? "↑↓ choisir · ↵ lancer · esc fermer" : "↑↓ choose · ↵ run · esc close"));
  }

  // fromHelp runs a key clicked in the keys window, on the chantier shown.
  fromHelp(k, cx) {
    closeOverlay(props().overlay);
    showPanel();
    if (k === "o" && this.d?.url) return open(this.d.url);
    if (k === "e") return run("cairn-detail.key:e");
    if (k === "ctrl+k") return this.askFor("-", cx, "palette", "--text", "");
    this.askFor("-", cx, "key", k);
  }

  helpWindow(t) {
    const fr = this.fr();
    const sections = this.d?.help ?? [];
    return v_flex()
      .id("cairn-help")
      .size_full()
      .min_h(0)
      .rounded(10)
      .overflow_hidden()
      .bg(t.popover)
      .text_color(t.foreground)
      .text_size(13)
      .child(
        h_flex()
          .h(44)
          .flex_none()
          .px(16)
          .items_center()
          .border_b(1)
          .border_color(t.border)
          .child(div().flex_1().font_semibold().child(fr ? "Raccourcis" : "Keys"))
          .child(div().id("help-close").text_size(14).text_color(t.dim).cursor_pointer().hover((s) => s.text_color(t.foreground)).on_click(() => closeOverlay(props().overlay)).child("×")),
      )
      .child(
        div()
          .flex_1()
          .min_h(0)
          .relative()
          .child(
            v_flex()
              .id("cairn-help-body")
              .absolute()
              .inset_0()
              .overflow_y_scroll()
              .px(12)
              .pb(12)
              .children(
                sections.flatMap((sec) => [
                  div().px(4).pt(14).pb(4).text_size(11.5).font_semibold().text_color(t.dim).child(sec.title),
                  ...sec.keys.map((k, i) =>
                    h_flex()
                      .id(`help-${sec.title}-${i}`)
                      .px(4)
                      .h(30)
                      .gap(10)
                      .items_center()
                      .rounded(7)
                      .when(Boolean(k.run), (e) => e.cursor_pointer().hover((s) => s.bg(t.hover)).on_click((_e, cx) => this.fromHelp(k.run, cx)))
                      .child(
                        div()
                          .min_w(52)
                          .flex_none()
                          .px(6)
                          .py(2)
                          .rounded(5)
                          .bg(t.raised)
                          .border_1()
                          .border_color(t.border)
                          .font_family(this.mono)
                          .text_size(11.5)
                          .text_color(t.accent)
                          .child(k.keys),
                      )
                      .child(div().flex_1().min_w(0).truncate().text_color(k.run ? t.foreground : t.muted).child(k.label)),
                  ),
                ]),
              ),
          )
          .child(Scrollbar.vertical("cairn-help-body").absolute().inset_0()),
      )
      .child(
        div()
          .flex_none()
          .px(16)
          .py(10)
          .border_t(1)
          .border_color(t.border)
          .text_size(11.5)
          .text_color(t.dim)
          .child(fr ? "Un clic lance l'action sur le chantier affiché. Les touches marchent aussi dans le panneau cairn, une fois cliqué." : "A click runs the action on the chantier shown. The keys work too in the cairn panel, once clicked."),
      );
  }

  iconButton(id, path, tip, onClick, t) {
    return div()
      .id(id)
      .flex_none()
      .p(3)
      .rounded(5)
      .text_color(t.dim)
      .cursor_pointer()
      .hover((s) => s.text_color(t.foreground).bg(t.hover))
      .tooltip(tip)
      .on_click((_e, cx) => onClick(cx))
      .child(svg(path).size(15));
  }

  render() {
    const t = theme();
    if (props()?.help) {
      this.mono = settings().font_family ?? "JetBrains Mono";
      return this.helpWindow(t);
    }
    this.mono = settings().font_family ?? "JetBrains Mono";
    const d = this.d;
    const fr = this.fr();
    const view = d?.view || "";
    let title = d?.title ?? "cairn";
    let body;
    if (!d) body = [div().pt(16).text_color(t.dim).child(fr ? "cairn démarre…" : "cairn is starting…")];
    else if (view === "how") {
      title = (fr ? "Comment ça marche · " : "How it works · ") + (d.how?.title ?? "");
      body = this.how(d, t);
    } else if (view === "comments") {
      title = `PR #${d.comments?.number ?? ""} · ${d.title ?? ""}`;
      body = this.comments(d, t);
    } else if (view === "pick") {
      title = d.pick?.reviews ? (fr ? "Relire une PR" : "Review a PR") : fr ? "Nouveau ticket" : "New ticket";
      body = this.pick(d, t);
    } else if (view === "settings") {
      title = fr ? "Réglages" : "Settings";
      body = this.settings(d, t);
    } else if (view === "board") {
      title = fr ? "Tableau par phase" : "Board by phase";
      body = this.board(d, t);
    } else body = this.home(d, t);
    if (d?.palette) body = [this.palette(d, t), ...body];
    else if (d?.overlay?.kind === "help") body = [this.overlay(d.overlay, t), ...body];
    const status = this.error || d?.busy || (this.pending ? "…" : d?.flash?.text);
    const buttons = d?.buttons ?? [];
    return v_flex()
      .id("cairn-detail")
      .track_focus(this.handle)
      .on_key_down((e, cx) => this.onKey(e, cx))
      .on_mouse_down("left", () => {
        if (!this.typing && !this.openBox()) this.handle.focus();
      })
      .size_full()
      .min_h(0)
      .rounded(10)
      .overflow_hidden()
      .bg(t.background)
      .border_1()
      .border_color(t.border)
      .text_color(t.foreground)
      .text_size(13)
      .child(
        h_flex()
          .h(42)
          .flex_none()
          .px(14)
          .gap(8)
          .items_center()
          .border_b(1)
          .border_color(t.border)
          .when(view !== "", (e) => e.child(this.link("back", fr ? "← Retour" : "← Back", (cx) => this.key("esc", cx), t, t.dim)))
          .when(view === "" && Boolean(d?.key), (e) => e.child(div().flex_none().font_family(this.mono).text_size(12).text_color(t.accent).child(d.key)))
          .child(div().flex_1().min_w(0).truncate().font_semibold().child(title))
          .child(this.iconButton("help-icon", "mods/cairn/help.svg", fr ? "Raccourcis (?)" : "Keys (?)", () => openHelp(), t))
          .child(this.iconButton("settings-icon", "mods/cairn/settings.svg", fr ? "Réglages (s)" : "Settings (s)", (cx) => this.askFor("-", cx, "key", "s"), t))
          .child(
            div()
              .id("close-panel")
              .flex_none()
              .text_size(14)
              .text_color(t.dim)
              .cursor_pointer()
              .hover((s) => s.text_color(t.foreground))
              .on_click(() => run("layout.hide", { id: "panel" }))
              .child("×"),
          ),
      )
      .when(Boolean(status), (e) =>
        e.child(
          div()
            .flex_none()
            .px(14)
            .py(6)
            .border_b(1)
            .border_color(t.border)
            .text_size(12)
            .text_color(this.error || d?.flash?.error ? t.ansi1 : t.muted)
            .child(status),
        ),
      )
      .child(
        div()
          .flex_1()
          .min_h(0)
          .relative()
          .child(v_flex().id("cairn-detail-body").absolute().inset_0().overflow_y_scroll().px(14).pb(20).children(body))
          .child(Scrollbar.vertical("cairn-detail-body").absolute().inset_0()),
      )
      .when(buttons.length > 0, (e) =>
        e.child(
          h_flex()
            .flex_none()
            .px(10)
            .py(8)
            .gap(6)
            .flex_wrap()
            .border_t(1)
            .border_color(t.border)
            .children(
              buttons.map((b, i) =>
                this.button(`foot-${b.key}`, b.label, { primary: d.primary && i === 0, enabled: b.enabled, hint: b.key === "enter" ? "↵" : b.key }, (cx) => this.key(b.key, cx), t),
              ),
            ),
        ),
      );
  }
}
