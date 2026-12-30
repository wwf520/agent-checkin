"""Settings and records windows for the Qoder Checkin desktop app.

UI language ported from Lucian UX/UI Prompt (MIT License, (c) 2026 Seokwoooo):
tokens.css --ux-* light/dark tokens, #025 field, #001 primary button, #433 switch,
#289 settings composition. Rendered with custom Tk canvas widgets in ui_theme.py.
"""
from __future__ import annotations

import json
import os
import re
import tkinter as tk
from tkinter import messagebox

import agent_checkin as core
import toast
import ui_theme as ui

try:
    import local_creds  # noqa: E402

    HAS_LOCAL_CREDS = True
except Exception:  # noqa: BLE001
    HAS_LOCAL_CREDS = False

CONFIG_PATH = core.DEFAULT_CONFIG
STATE_PATH = core.DEFAULT_STATE
LOG_DIR = core.LOG_DIR
DEFAULT_SCHEDULE = "10:08"

STATUS_STYLES = {
    "claimed": ("已领取", "mint"),
    "already": ("已签到", "accent2"),
    "no_campaign": ("无活动", "ink3"),
    "disabled": ("已停用", "ink3"),
    "error": ("失败", "danger"),
    "unauthorized": ("凭证失效", "danger"),
    "dry_run": ("试运行", "warn"),
}


def load_config() -> dict:
    try:
        cfg = json.loads(CONFIG_PATH.read_text(encoding="utf-8"))
    except (FileNotFoundError, json.JSONDecodeError):
        cfg = {}
    if not isinstance(cfg, dict):
        cfg = {}
    cfg.setdefault("accounts", [])
    if not isinstance(cfg.get("accounts"), list):
        cfg["accounts"] = []
    cfg.setdefault("notify", {"enabled": False})
    if not isinstance(cfg.get("notify"), dict):
        cfg["notify"] = {"enabled": False}
    cfg.setdefault("schedule", {"time": DEFAULT_SCHEDULE})
    if not isinstance(cfg.get("schedule"), dict):
        cfg["schedule"] = {"time": DEFAULT_SCHEDULE}
    return cfg


def save_config(cfg: dict) -> None:
    CONFIG_PATH.write_text(json.dumps(cfg, ensure_ascii=False, indent=2), encoding="utf-8")
    try:
        CONFIG_PATH.chmod(0o600)
    except OSError:
        pass


def _truncate(text: str, limit: int) -> str:
    text = str(text or "")
    return text if len(text) <= limit else text[: limit - 1] + "…"


def _truncate_units(text: str, max_units: int) -> str:
    text = str(text or "")
    used, out = 0, []
    for ch in text:
        width = 2 if ord(ch) > 0x7F else 1
        if used + width > max_units - 1:
            return "".join(out) + "…"
        out.append(ch)
        used += width
    return text


class AccountRow(tk.Canvas):
    def __init__(self, parent, palette: dict, account: dict, *, selected=False, command=None, bg=None, width=250, height=64):
        self._bg = bg or palette["surface"]
        super().__init__(parent, width=width, height=height, bg=self._bg, highlightthickness=0, bd=0, cursor="hand2", takefocus=1)
        self.palette = palette
        self.account = account
        self._selected = selected
        self._command = command
        self._hover = False
        self._focus = False
        self.bind("<Configure>", lambda _e: self._draw())
        self.bind("<Enter>", lambda _e: self._set_hover(True))
        self.bind("<Leave>", lambda _e: self._set_hover(False))
        self.bind("<Button-1>", self._click)
        self.bind("<Return>", lambda _e: self.invoke())
        self.bind("<KeyPress-space>", lambda _e: self.invoke())
        self.bind("<FocusIn>", lambda _e: self._set_focus(True))
        self.bind("<FocusOut>", lambda _e: self._set_focus(False))

    def _set_hover(self, value):
        self._hover = value
        self._draw()

    def _set_focus(self, value):
        self._focus = value
        self._draw()

    def _click(self, _e=None):
        try:
            self.focus_set()
        except Exception:
            pass
        self.invoke()

    def invoke(self):
        if self._command:
            self._command()

    def _draw(self):
        w, h = self.winfo_width(), self.winfo_height()
        if w <= 6 or h <= 6:
            return
        self.delete("all")
        p = self.palette
        if self._focus:
            draw = ui.draw_bordered_round_rect(self, 0, 0, w - 1, h - 1, 16, self._bg, p["accent"], 2, tags=("focus",))
            _ = draw
        fill = p["accent_soft"] if self._selected else (p["surface2"] if self._hover else self._bg)
        border = p["accent"] if self._selected else fill
        ui.draw_bordered_round_rect(self, 2, 2, w - 3, h - 3, 14, fill, border, 1, tags=("bg",))
        name = str(self.account.get("name") or "未命名")
        token = str(self.account.get("token") or "")
        enabled = bool(self.account.get("enabled", True))
        d = 30
        ax, ay = 18, (h - d) / 2
        avatar_fill = p["accent"] if self._selected else p["accent_soft"]
        avatar_fg = p["accent_ink"] if self._selected else p["accent"]
        self.create_oval(ax, ay, ax + d, ay + d, fill=avatar_fill, outline="")
        self.create_text(ax + d / 2, h / 2, text=(name.strip()[:2] or "Q"), fill=avatar_fg, font=ui.font(9, "bold"))
        tx = ax + d + 10
        self.create_text(tx, 23, anchor="w", text=_truncate_units(name, 26), fill=p["ink"], font=ui.font(10, "bold"))
        masked = (token[:8] + "…") if len(token) > 8 else (token or "未填写 Token")
        self.create_text(tx, 43, anchor="w", text=masked, fill=p["ink3"], font=ui.font(8, "normal", mono=True))
        status_color = p["mint"] if enabled else p["ink3"]
        self.create_text(w - 30, h / 2, anchor="e", text="启用" if enabled else "停用", fill=status_color, font=ui.font(8, "bold"))
        self.create_oval(w - 22, h / 2 - 3, w - 16, h / 2 + 3, fill=status_color, outline="")


class RecordsWindow:
    def __init__(self) -> None:
        cfg = load_config()
        p = ui.resolve_palette(cfg.get("uiTheme"))
        self.palette = p
        self.win = tk.Tk()
        self.win.title("Qoder 自动签到 — 签到记录")
        self.win.configure(bg=p["page"])
        self.win.minsize(680, 480)
        ui.init_fonts(self.win)
        ui.center_window(self.win, 780, 560)

        header = tk.Frame(self.win, bg=p["page"])
        header.pack(fill="x", padx=24, pady=(18, 10))
        hleft = tk.Frame(header, bg=p["page"])
        hleft.pack(side="left")
        tk.Label(hleft, text="签到记录", bg=p["page"], fg=p["ink"], font=ui.font(17, "bold")).pack(anchor="w")
        tk.Label(hleft, text="最近 20 次运行结果与账号状态", bg=p["page"], fg=p["ink2"], font=ui.font(9)).pack(anchor="w", pady=(2, 0))
        hactions = tk.Frame(header, bg=p["page"])
        hactions.pack(side="right")
        ui.RoundButton(hactions, p, "打开日志目录", self._open_logs, variant="soft", width=124, height=38, bg=p["page"]).pack(side="left", padx=(0, 8))
        ui.RoundButton(hactions, p, "关闭", self.win.destroy, variant="outline", width=72, height=38, bg=p["page"]).pack(side="left")

        state = core.load_state(STATE_PATH)
        last = state.get("lastRun") or {}
        stats = tk.Frame(self.win, bg=p["page"])
        stats.pack(fill="x", padx=24, pady=(0, 10))
        for i, (caption, key, color_key) in enumerate((("成功", "claimed", "mint"), ("跳过", "already", "accent2"), ("失败", "failed", "danger"))):
            card = ui.RoundedPanel(stats, p, fill=p["surface"], border=p["line"], radius=16, padding=12, bg=p["page"], height=76)
            card.pack(side="left", fill="x", expand=True, padx=(0, 10 if i < 2 else 0))
            tk.Label(card.body, text=str(last.get(key, 0)), bg=p["surface"], fg=p[color_key], font=ui.font(18, "bold")).pack(anchor="w")
            tk.Label(card.body, text=caption, bg=p["surface"], fg=p["ink2"], font=ui.font(9)).pack(anchor="w")

        panel = ui.RoundedPanel(self.win, p, fill=p["surface"], border=p["line"], radius=22, padding=14, bg=p["page"], height=360)
        panel.pack(fill="both", expand=True, padx=24, pady=(0, 20))
        body = panel.body
        self.text = tk.Text(
            body, wrap="none", bg=p["surface"], fg=p["ink"], relief="flat", bd=0, highlightthickness=0,
            font=ui.font(10, "normal", mono=True), padx=8, pady=6, insertwidth=0, cursor="arrow",
        )
        self.text.pack(side="left", fill="both", expand=True)
        sb = tk.Scrollbar(
            body, orient="vertical", command=self.text.yview, bg=p["surface3"], troughcolor=p["surface"],
            activebackground=p["line2"], relief="flat", bd=0, width=8, highlightthickness=0,
        )
        sb.pack(side="right", fill="y")
        self.text.configure(yscrollcommand=sb.set)
        self._configure_tags(p)
        self._fill(state)
        self.win.mainloop()

    def _configure_tags(self, p: dict) -> None:
        self.text.tag_configure("muted", foreground=p["ink3"])
        self.text.tag_configure("run", foreground=p["ink"], font=ui.font(10, "bold", mono=True))
        self.text.tag_configure("claimed", foreground=p["mint"])
        self.text.tag_configure("already", foreground=p["accent2"])
        self.text.tag_configure("failed", foreground=p["danger"])
        self.text.tag_configure("idle", foreground=p["ink2"])

    def _fill(self, state: dict) -> None:
        self.text.configure(state="normal")
        self.text.delete("1.0", "end")
        runs = (state.get("runs") or [])[-20:]
        runs.reverse()
        if not runs:
            self.text.insert("end", "暂无签到记录。\n点击托盘菜单「立即签到」或设置页「一键签到」开始第一次签到。\n", "muted")
        for run in runs:
            head = f"● {run.get('time')}" + ("  [试运行]" if run.get("dryRun") else "")
            self.text.insert("end", head + "\n", "run")
            for res in run.get("results", []):
                status = str(res.get("status") or "")
                if status in ("error", "unauthorized"):
                    tag = "failed"
                elif status == "claimed":
                    tag = "claimed"
                elif status in ("already", "no_campaign"):
                    tag = "already"
                else:
                    tag = "idle"
                credits = res.get("creditsAfter")
                extra = f" | 余额 {credits:.2f}" if isinstance(credits, (int, float)) else ""
                self.text.insert(
                    "end",
                    f"   [{status}] {res.get('name')} {res.get('message', '')}{extra}\n",
                    tag,
                )
            self.text.insert("end", "\n")
        self.text.configure(state="disabled")

    def _open_logs(self) -> None:
        LOG_DIR.mkdir(parents=True, exist_ok=True)
        os.startfile(LOG_DIR)  # noqa: S606 - Windows 资源管理器打开


class SettingsWindow:
    ACCOUNT_FIELDS = (
        ("name", "备注名"),
        ("token", "Token"),
        ("machineId", "machineId"),
        ("machineCode", "machineCode"),
        ("machineToken", "machineToken"),
        ("machineType", "machineType"),
    )
    NOTIFY_TYPES = (
        ("serverchan", "Server酱"),
        ("wecom", "企业微信"),
        ("telegram", "Telegram"),
        ("generic", "通用 Webhook"),
    )
    NOTIFY_FIELDS = {
        "serverchan": (("sendKey", "SendKey"),),
        "wecom": (("webhook", "Webhook 地址"),),
        "telegram": (("botToken", "Bot Token"), ("chatId", "Chat ID")),
        "generic": (("webhook", "Webhook 地址"),),
    }

    def __init__(self, on_saved=None, on_checkin=None, is_busy=None) -> None:
        self.on_saved = on_saved
        self.on_checkin = on_checkin
        self.is_busy = is_busy or (lambda: False)
        self.win = tk.Tk()
        self.cfg = load_config()
        self.palette = ui.resolve_palette(self.cfg.get("uiTheme"))
        self.p = self.palette
        ui.init_fonts(self.win)

        notify_cfg = self.cfg["notify"]
        self.notify_type = str(notify_cfg.get("type") or "serverchan")
        if self.notify_type not in [key for key, _ in self.NOTIFY_TYPES]:
            self.notify_type = "serverchan"
        self.account_vars = {field: tk.StringVar(master=self.win) for field, _ in self.ACCOUNT_FIELDS}
        self.enabled_var = tk.BooleanVar(master=self.win, value=True)
        self.schedule_var = tk.StringVar(master=self.win, value=str(self.cfg["schedule"].get("time") or DEFAULT_SCHEDULE))
        self.notify_enabled_var = tk.BooleanVar(master=self.win, value=bool(notify_cfg.get("enabled")))
        self.notify_vars = {
            key: tk.StringVar(master=self.win, value=str(notify_cfg.get(key) or ""))
            for key in ("sendKey", "webhook", "botToken", "chatId")
        }
        self.current_idx: int | None = None
        self.token_visible = False
        self.account_rows: list[AccountRow] = []
        self.tab_frames: dict[str, tk.Frame] = {}
        self.nav_buttons: dict[str, ui.NavButton] = {}
        self.account_fields: dict[str, ui.Field] = {}
        self.notify_fields: dict[str, ui.Field] = {}
        self.notify_choice_buttons: dict[str, ui.RoundButton] = {}
        self._saved_job = None
        self._poll_job = None
        self._checkin_busy_visible = False
        self._fields_enabled = True

        self._setup_window()
        self._build_sidebar()
        self._build_main()
        self._build_accounts_tab()
        self._build_schedule_tab()
        self._refresh_notify_choices()
        self._update_notify_fields()
        self._refresh_accounts()
        if self.cfg["accounts"]:
            self._select_account(0, store=False)
        else:
            self._show_empty_account()
        self._switch_tab("accounts")
        self._refresh_status()
        self._sync_checkin_state()
        self._poll_job = self.win.after(400, self._poll_busy)
        self.win.mainloop()

    # ------------------------------------------------------------------ window
    def _setup_window(self) -> None:
        p = self.p
        self.win.title("Qoder 自动签到 — 设置")
        self.win.configure(bg=p["page"])
        self.win.minsize(940, 600)
        self.win.protocol("WM_DELETE_WINDOW", self._close)
        sw, sh = self.win.winfo_screenwidth(), self.win.winfo_screenheight()
        width = max(940, min(1120, sw - 70))
        height = max(600, min(700, sh - 90))
        ui.center_window(self.win, width, height)
        self.win.grid_columnconfigure(0, weight=0, minsize=228)
        self.win.grid_columnconfigure(1, weight=0, minsize=1)
        self.win.grid_columnconfigure(2, weight=1)
        self.win.grid_rowconfigure(0, weight=1)

    def _build_sidebar(self) -> None:
        p = self.p
        side = tk.Frame(self.win, bg=p["surface"], width=228)
        side.grid(row=0, column=0, sticky="nsew")
        side.grid_propagate(False)
        tk.Frame(self.win, bg=p["line"], width=1).grid(row=0, column=1, sticky="ns")

        brand = tk.Frame(side, bg=p["surface"])
        brand.pack(fill="x", padx=18, pady=(18, 0))
        ui.brand_icon(brand, p, 34, bg=p["surface"]).pack(side="left")
        btext = tk.Frame(brand, bg=p["surface"])
        btext.pack(side="left", padx=(10, 0))
        tk.Label(btext, text="Qoder 签到", bg=p["surface"], fg=p["ink"], font=ui.font(13, "bold")).pack(anchor="w")
        tk.Label(btext, text="CN · 每日 100 Credits", bg=p["surface"], fg=p["ink3"], font=ui.font(8)).pack(anchor="w", pady=(1, 0))

        nav = tk.Frame(side, bg=p["surface"])
        nav.pack(fill="x", padx=14, pady=(22, 0))
        for key, label in (("accounts", "账号管理"), ("schedule", "定时与通知")):
            btn = ui.NavButton(nav, p, label, lambda k=key: self._switch_tab(k), width=200, height=40, bg=p["surface"])
            btn.pack(fill="x", pady=2)
            self.nav_buttons[key] = btn

        tk.Frame(side, bg=p["surface"]).pack(fill="both", expand=True)

        self.status_panel = ui.RoundedPanel(
            side, p, fill=p["surface2"], border=p["line"], radius=18, padding=12,
            bg=p["surface"], height=150, width=200,
        )
        self.status_panel.pack(padx=14, pady=(0, 10))
        st = self.status_panel.body
        top = tk.Frame(st, bg=p["surface2"])
        top.pack(fill="x")
        tk.Label(top, text="上次签到", bg=p["surface2"], fg=p["ink2"], font=ui.font(9, "bold")).pack(side="left")
        self.status_time_label = tk.Label(top, text="--", bg=p["surface2"], fg=p["ink3"], font=ui.font(8))
        self.status_time_label.pack(side="right")
        self.status_rows = tk.Frame(st, bg=p["surface2"])
        self.status_rows.pack(fill="x", pady=(8, 0))

        ui.RoundButton(
            side, p, "打开日志目录", self._open_logs, variant="ghost", width=200, height=36, font_size=9, bg=p["surface"]
        ).pack(padx=14, pady=(0, 16))

    def _build_main(self) -> None:
        p = self.p
        main = tk.Frame(self.win, bg=p["page"])
        main.grid(row=0, column=2, sticky="nsew")
        main.grid_rowconfigure(1, weight=1)
        main.grid_columnconfigure(0, weight=1)

        header = tk.Frame(main, bg=p["page"])
        header.grid(row=0, column=0, sticky="ew", padx=24, pady=(16, 8))
        header.grid_columnconfigure(0, weight=1)
        hleft = tk.Frame(header, bg=p["page"])
        hleft.grid(row=0, column=0, sticky="w")
        self.page_title_var = tk.StringVar(master=self.win, value="账号管理")
        self.page_subtitle_var = tk.StringVar(master=self.win, value="管理登录凭证、设备指纹与启用状态")
        tk.Label(hleft, textvariable=self.page_title_var, bg=p["page"], fg=p["ink"], font=ui.font(17, "bold")).pack(anchor="w")
        tk.Label(hleft, textvariable=self.page_subtitle_var, bg=p["page"], fg=p["ink2"], font=ui.font(9)).pack(anchor="w", pady=(2, 0))

        hright = tk.Frame(header, bg=p["page"])
        hright.grid(row=0, column=1, sticky="e")
        self.checkin_btn = ui.RoundButton(
            hright, p, "一键签到", self._one_click_checkin, variant="primary", width=136, height=42, font_size=10, bg=p["page"]
        )
        self.checkin_btn.pack(side="right")
        self.account_pill = ui.Pill(hright, p, text="0 个账号", bg=p["page"])
        self.account_pill.pack(side="right", padx=(0, 10))

        self.content = tk.Frame(main, bg=p["page"])
        self.content.grid(row=1, column=0, sticky="nsew", padx=24, pady=(0, 4))
        self.content.grid_rowconfigure(0, weight=1)
        self.content.grid_columnconfigure(0, weight=1)

        footer = tk.Frame(main, bg=p["page"])
        footer.grid(row=2, column=0, sticky="ew", padx=24, pady=(8, 14))
        tk.Frame(footer, bg=p["line"], height=1).pack(fill="x", pady=(0, 10))
        frow = tk.Frame(footer, bg=p["page"])
        frow.pack(fill="x")
        self.save_hint_label = tk.Label(
            frow, text="修改后点击保存写入 config.json", bg=p["page"], fg=p["ink3"], font=ui.font(9)
        )
        self.save_hint_label.pack(side="left")
        self.save_btn = ui.RoundButton(
            frow, p, "保存配置", self._save, variant="ink", width=136, height=40, font_size=10, bg=p["page"]
        )
        self.save_btn.pack(side="right")

    # --------------------------------------------------------------- accounts
    def _build_accounts_tab(self) -> None:
        p = self.p
        tab = tk.Frame(self.content, bg=p["page"])
        tab.grid(row=0, column=0, sticky="nsew")
        tab.grid_rowconfigure(0, weight=1)
        tab.grid_columnconfigure(0, weight=0, minsize=322)
        tab.grid_columnconfigure(1, weight=1)
        self.tab_frames["accounts"] = tab

        card = ui.RoundedPanel(tab, p, fill=p["surface"], border=p["line"], radius=22, padding=16, bg=p["page"], height=400)
        card.grid(row=0, column=0, sticky="nsew", padx=(0, 14))
        body = card.body
        head = tk.Frame(body, bg=p["surface"])
        head.pack(fill="x")
        tk.Label(head, text="账号", bg=p["surface"], fg=p["ink"], font=ui.font(11, "bold")).pack(side="left")
        self.account_count_label = tk.Label(head, text="0 个", bg=p["surface"], fg=p["ink3"], font=ui.font(9))
        self.account_count_label.pack(side="right")
        self.account_scroll = ui.ScrollFrame(body, p, bg=p["surface"], height=240)
        self.account_scroll.pack(fill="both", expand=True, pady=(10, 10))
        btns = tk.Frame(body, bg=p["surface"])
        btns.pack(fill="x")
        ui.RoundButton(btns, p, "新增账号", self._add_account, variant="soft", width=128, height=38, bg=p["surface"]).pack(side="left")
        ui.RoundButton(btns, p, "导入本机凭证", self._import_local, variant="outline", width=142, height=38, bg=p["surface"]).pack(side="left", padx=(8, 0))

        detail = ui.RoundedPanel(tab, p, fill=p["surface"], border=p["line"], radius=22, padding=18, bg=p["page"], height=400)
        detail.grid(row=0, column=1, sticky="nsew")
        db = detail.body
        top = tk.Frame(db, bg=p["surface"])
        top.pack(fill="x")
        dleft = tk.Frame(top, bg=p["surface"])
        dleft.pack(side="left")
        tk.Label(dleft, text="账号详情", bg=p["surface"], fg=p["ink"], font=ui.font(11, "bold")).pack(anchor="w")
        self.detail_name_label = tk.Label(dleft, text="选择一个账号查看与编辑", bg=p["surface"], fg=p["ink3"], font=ui.font(9))
        self.detail_name_label.pack(anchor="w", pady=(1, 0))
        dright = tk.Frame(top, bg=p["surface"])
        dright.pack(side="right")
        self.enabled_switch = ui.RoundSwitch(dright, p, self.enabled_var, bg=p["surface"])
        self.enabled_switch.pack(side="left")
        tk.Label(dright, text="启用", bg=p["surface"], fg=p["ink2"], font=ui.font(9)).pack(side="left", padx=(6, 12))
        self.delete_btn = ui.RoundButton(dright, p, "删除", self._del_account, variant="danger", width=64, height=34, font_size=9, bg=p["surface"])
        self.delete_btn.pack(side="left")

        form = tk.Frame(db, bg=p["surface"])
        form.pack(fill="x", pady=(12, 0))
        form.grid_columnconfigure(0, weight=1, uniform="fields")
        form.grid_columnconfigure(1, weight=1, uniform="fields")
        self.account_fields["name"] = ui.Field(form, p, "备注名", self.account_vars["name"], bg=p["surface"])
        self.account_fields["name"].grid(row=0, column=0, columnspan=2, sticky="ew", pady=(0, 8))
        self.account_fields["token"] = ui.Field(
            form, p, "Token", self.account_vars["token"], bg=p["surface"], show="•", mono=True,
            trailing_text="显示", trailing_command=self._toggle_token,
        )
        self.account_fields["token"].grid(row=1, column=0, columnspan=2, sticky="ew", pady=(0, 8))

        fp_head = tk.Frame(form, bg=p["surface"])
        fp_head.grid(row=2, column=0, columnspan=2, sticky="ew", pady=(2, 4))
        tk.Label(fp_head, text="设备指纹", bg=p["surface"], fg=p["ink2"], font=ui.font(9, "bold")).pack(side="left")
        tk.Label(fp_head, text="可选，留空则使用默认值", bg=p["surface"], fg=p["ink3"], font=ui.font(8)).pack(side="left", padx=(8, 0))
        for row_idx, (left_key, left_label, right_key, right_label) in enumerate(
            (("machineId", "machineId", "machineCode", "machineCode"), ("machineToken", "machineToken", "machineType", "machineType")),
            start=3,
        ):
            lf = ui.Field(form, p, left_label, self.account_vars[left_key], bg=p["surface"], mono=True)
            lf.grid(row=row_idx, column=0, sticky="ew", padx=(0, 8), pady=(0, 8))
            rf = ui.Field(form, p, right_label, self.account_vars[right_key], bg=p["surface"], mono=True)
            rf.grid(row=row_idx, column=1, sticky="ew", pady=(0, 8))
            self.account_fields[left_key] = lf
            self.account_fields[right_key] = rf

    def _load_form(self, idx: int) -> None:
        acc = self.cfg["accounts"][idx]
        for field, _ in self.ACCOUNT_FIELDS:
            self.account_vars[field].set(str(acc.get(field) or ""))
        self.enabled_var.set(bool(acc.get("enabled", True)))
        self.token_visible = False
        self.account_fields["token"].set_show("•")
        self.account_fields["token"].set_trailing_text("显示")
        self.detail_name_label.configure(text="正在编辑：" + _truncate(str(acc.get("name") or "未命名"), 22))
        self._set_form_enabled(True)

    def _set_form_enabled(self, enabled: bool) -> None:
        self._fields_enabled = enabled
        for field in self.account_fields.values():
            field.set_enabled(enabled)
        self.enabled_switch.set_disabled(not enabled)
        self.delete_btn.set_disabled(not enabled)

    def _show_empty_account(self) -> None:
        for var in self.account_vars.values():
            var.set("")
        self.enabled_var.set(False)
        self.detail_name_label.configure(text="还没有账号，点击左侧新增或导入")
        self._set_form_enabled(False)

    def _refresh_accounts(self) -> None:
        for row in self.account_rows:
            row.destroy()
        self.account_rows = []
        for idx, acc in enumerate(self.cfg["accounts"]):
            row = AccountRow(
                self.account_scroll.inner, self.p, acc, selected=(idx == self.current_idx),
                command=lambda i=idx: self._select_account(i), bg=self.p["surface"],
            )
            row.pack(fill="x", pady=(0, 4))
            self.account_scroll.bind_wheel(row)
            self.account_rows.append(row)
        count = len(self.cfg["accounts"])
        self.account_count_label.configure(text=f"{count} 个")
        self.account_pill.set(f"{count} 个账号")
        self.account_scroll.inner.update_idletasks()
        self.account_scroll.canvas.configure(scrollregion=self.account_scroll.canvas.bbox("all"))

    def _select_account(self, idx: int, store: bool = True) -> None:
        if idx < 0 or idx >= len(self.cfg["accounts"]):
            return
        if store and self.current_idx is not None and self.current_idx < len(self.cfg["accounts"]):
            self._store_form()
        self.current_idx = idx
        self._load_form(idx)
        self._refresh_accounts()

    def _store_form(self) -> None:
        if self.current_idx is None or self.current_idx >= len(self.cfg["accounts"]):
            return
        acc = self.cfg["accounts"][self.current_idx]
        for field, var in self.account_vars.items():
            value = var.get().strip()
            if value or field in ("name", "token"):
                acc[field] = value
            else:
                acc.pop(field, None)
        acc["enabled"] = bool(self.enabled_var.get())

    def _toggle_token(self) -> None:
        if not self._fields_enabled:
            return
        self.token_visible = not self.token_visible
        self.account_fields["token"].set_show("" if self.token_visible else "•")
        self.account_fields["token"].set_trailing_text("隐藏" if self.token_visible else "显示")

    def _add_account(self) -> None:
        self._store_form()
        names = {str(a.get("name") or "") for a in self.cfg["accounts"]}
        n = len(self.cfg["accounts"]) + 1
        while f"账号{n}" in names:
            n += 1
        self.cfg["accounts"].append({"name": f"账号{n}", "enabled": True})
        self._select_account(len(self.cfg["accounts"]) - 1, store=False)
        self._refresh_status()
        self._sync_checkin_state()
        self.win.after(60, self.account_fields["name"].focus_entry)

    def _del_account(self) -> None:
        idx = self.current_idx
        if idx is None or idx >= len(self.cfg["accounts"]):
            return
        name = str(self.cfg["accounts"][idx].get("name") or "该账号")
        if not messagebox.askyesno("删除账号", f"确定删除「{name}」吗？\n保存配置后该账号会从 config.json 移除。", parent=self.win):
            return
        self.cfg["accounts"].pop(idx)
        if self.cfg["accounts"]:
            self.current_idx = min(idx, len(self.cfg["accounts"]) - 1)
            self._load_form(self.current_idx)
        else:
            self.current_idx = None
            self._show_empty_account()
        self._refresh_accounts()
        self._refresh_status()
        self._sync_checkin_state()

    def _import_local(self) -> None:
        if not HAS_LOCAL_CREDS:
            toast.show_toast("Qoder 自动签到", "需要安装 cryptography 才能读取本机凭证")
            return
        try:
            account = local_creds.collect_local_account()
        except Exception as exc:  # noqa: BLE001
            toast.show_toast("Qoder 自动签到", f"读取本机凭证失败: {exc}")
            return
        self._store_form()
        account["name"] = f"{account.get('name', '本机账号')}(本机)"
        account.pop("source", None)
        self.cfg["accounts"].append(account)
        self._select_account(len(self.cfg["accounts"]) - 1, store=False)
        self._refresh_status()
        self._sync_checkin_state()
        toast.show_toast("Qoder 自动签到", "已导入本机凭证，点击保存配置后生效")

    # ------------------------------------------------------ schedule & notify
    def _build_schedule_tab(self) -> None:
        p = self.p
        tab = tk.Frame(self.content, bg=p["page"])
        tab.grid(row=0, column=0, sticky="nsew")
        tab.grid_rowconfigure(0, weight=1)
        tab.grid_columnconfigure(0, weight=0, minsize=330)
        tab.grid_columnconfigure(1, weight=1)
        self.tab_frames["schedule"] = tab

        sched = ui.RoundedPanel(tab, p, fill=p["surface"], border=p["line"], radius=22, padding=18, bg=p["page"], height=400)
        sched.grid(row=0, column=0, sticky="nsew", padx=(0, 14))
        sb = sched.body
        tk.Label(sb, text="每日定时", bg=p["surface"], fg=p["ink"], font=ui.font(11, "bold")).pack(anchor="w")
        tk.Label(
            sb, text="活动每日 10:00 (UTC+8) 刷新，建议把签到时间设在 10:05 之后。",
            bg=p["surface"], fg=p["ink2"], font=ui.font(9), wraplength=278, justify="left",
        ).pack(anchor="w", pady=(6, 12))
        self.schedule_field = ui.Field(sb, p, "自动签到时间 (HH:MM)", self.schedule_var, bg=p["surface"], width=160)
        self.schedule_field.pack(anchor="w")
        preset_row = tk.Frame(sb, bg=p["surface"])
        preset_row.pack(fill="x", pady=(12, 12))
        tk.Label(preset_row, text="常用", bg=p["surface"], fg=p["ink3"], font=ui.font(8)).pack(side="left", padx=(0, 6))
        for preset in ("10:05", "10:08", "10:30"):
            ui.RoundButton(
                preset_row, p, preset, lambda t=preset: self._set_schedule(t),
                variant="outline", width=68, height=34, font_size=9, bg=p["surface"],
            ).pack(side="left", padx=(0, 6))
        note = ui.RoundedPanel(sb, p, fill=p["surface2"], border=p["surface2"], radius=14, padding=12, bg=p["surface"], height=96)
        note.pack(fill="x")
        tk.Label(
            note.body,
            text="电脑关机期间的漏签会在下次启动时自动补签；需要 7×24 不漏签请部署到服务器。",
            bg=p["surface2"], fg=p["ink2"], font=ui.font(9), wraplength=248, justify="left",
        ).pack(anchor="w")

        notify = ui.RoundedPanel(tab, p, fill=p["surface"], border=p["line"], radius=22, padding=18, bg=p["page"], height=400)
        notify.grid(row=0, column=1, sticky="nsew")
        nb = notify.body
        ntop = tk.Frame(nb, bg=p["surface"])
        ntop.pack(fill="x")
        tk.Label(ntop, text="通知推送", bg=p["surface"], fg=p["ink"], font=ui.font(11, "bold")).pack(side="left")
        nright = tk.Frame(ntop, bg=p["surface"])
        nright.pack(side="right")
        ui.RoundSwitch(nright, p, self.notify_enabled_var, bg=p["surface"]).pack(side="left")
        tk.Label(nright, text="启用", bg=p["surface"], fg=p["ink2"], font=ui.font(9)).pack(side="left", padx=(6, 0))
        tk.Label(
            nb, text="签到完成后可推送到 Server酱、企业微信、Telegram 或通用 Webhook。本机托盘通知始终开启。",
            bg=p["surface"], fg=p["ink2"], font=ui.font(9), wraplength=410, justify="left",
        ).pack(anchor="w", pady=(6, 12))

        tk.Label(nb, text="推送渠道", bg=p["surface"], fg=p["ink2"], font=ui.font(9, "bold")).pack(anchor="w", pady=(0, 6))
        choices = tk.Frame(nb, bg=p["surface"])
        choices.pack(fill="x")
        widths = {"serverchan": 96, "wecom": 96, "telegram": 96, "generic": 116}
        for key, label in self.NOTIFY_TYPES:
            btn = ui.RoundButton(
                choices, p, label, lambda k=key: self._select_notify_type(k),
                variant="choice", width=widths[key], height=36, font_size=9, bg=p["surface"],
                selected=(key == self.notify_type),
            )
            btn.pack(side="left", padx=(0, 8))
            self.notify_choice_buttons[key] = btn

        self.notify_host = tk.Frame(nb, bg=p["surface"])
        self.notify_host.pack(fill="x", pady=(12, 0))
        labels = {"sendKey": "SendKey", "webhook": "Webhook 地址", "botToken": "Bot Token", "chatId": "Chat ID"}
        for key in ("sendKey", "webhook", "botToken", "chatId"):
            self.notify_fields[key] = ui.Field(
                self.notify_host, p, labels[key], self.notify_vars[key], bg=p["surface"],
                mono=key != "chatId",
            )
        tk.Label(
            nb, text="通知发送失败不会影响签到结果。", bg=p["surface"], fg=p["ink3"], font=ui.font(8)
        ).pack(anchor="w", pady=(6, 0))

    def _set_schedule(self, value: str) -> None:
        self.schedule_var.set(value)

    def _refresh_notify_choices(self) -> None:
        for key, btn in self.notify_choice_buttons.items():
            btn.set_selected(key == self.notify_type)

    def _select_notify_type(self, key: str) -> None:
        if key not in self.NOTIFY_FIELDS:
            return
        self.notify_type = key
        self._refresh_notify_choices()
        self._update_notify_fields()

    def _update_notify_fields(self) -> None:
        for field in self.notify_fields.values():
            field.pack_forget()
        keys = self.NOTIFY_FIELDS.get(self.notify_type, ())
        for i, (field_key, _label) in enumerate(keys):
            self.notify_fields[field_key].pack(fill="x", pady=(0, 10 if i < len(keys) - 1 else 0))

    # --------------------------------------------------------------- checking
    def _one_click_checkin(self) -> None:
        if self.is_busy():
            self._sync_checkin_state()
            return
        if not self.on_checkin:
            return
        self.on_checkin()
        self._checkin_busy_visible = True
        self._sync_checkin_state()

    def _sync_checkin_state(self) -> None:
        busy = bool(self.is_busy())
        self._checkin_busy_visible = busy
        if not self.cfg["accounts"] and not busy:
            self.checkin_btn.set_text("一键签到")
            self.checkin_btn.set_disabled(True)
        else:
            self.checkin_btn.set_text("签到中…" if busy else "一键签到")
            self.checkin_btn.set_disabled(busy or self.on_checkin is None)

    def _poll_busy(self) -> None:
        try:
            if not self.win.winfo_exists():
                return
            busy = bool(self.is_busy())
            if busy != self._checkin_busy_visible:
                self._sync_checkin_state()
                if not busy:
                    self._refresh_status()
            self._poll_job = self.win.after(400, self._poll_busy)
        except Exception:  # noqa: BLE001
            pass

    # ------------------------------------------------------------ status view
    def _refresh_status(self) -> None:
        p = self.p
        state = core.load_state(STATE_PATH)
        last = state.get("lastRun") or {}
        raw_time = str(last.get("time") or "")
        display_time = raw_time.replace("T", " ")[5:16] if len(raw_time) >= 16 else (raw_time or "还没运行")
        self.status_time_label.configure(text=display_time)
        for child in self.status_rows.winfo_children():
            child.destroy()
        accounts = self.cfg["accounts"]
        if not accounts:
            tk.Label(self.status_rows, text="还没有账号", bg=p["surface2"], fg=p["ink3"], font=ui.font(9)).pack(anchor="w")
        else:
            for acc in accounts[:4]:
                name = str(acc.get("name") or "?")
                info = (state.get("accounts") or {}).get(name) or {}
                status = str(info.get("status") or ("disabled" if not acc.get("enabled", True) else ""))
                label, color_key = STATUS_STYLES.get(status, ("待运行", "ink3"))
                row = tk.Frame(self.status_rows, bg=p["surface2"])
                row.pack(fill="x", pady=2)
                dot = tk.Canvas(row, width=8, height=8, bg=p["surface2"], highlightthickness=0, bd=0)
                dot.pack(side="left", pady=(5, 0))
                dot.create_oval(1, 1, 7, 7, fill=p[color_key], outline="")
                tk.Label(row, text=_truncate(name, 12), bg=p["surface2"], fg=p["ink"], font=ui.font(9)).pack(side="left", padx=(6, 0))
                tk.Label(row, text=label, bg=p["surface2"], fg=p[color_key], font=ui.font(8, "bold")).pack(side="right")
            if len(accounts) > 4:
                tk.Label(
                    self.status_rows, text=f"另有 {len(accounts) - 4} 个账号", bg=p["surface2"], fg=p["ink3"], font=ui.font(8)
                ).pack(anchor="w", pady=(2, 0))
        rows = min(len(accounts), 4) + (1 if len(accounts) > 4 else 0)
        self.status_panel.configure(height=max(96, 58 + max(1, rows) * 24))

    # ------------------------------------------------------------------ tabs
    def _switch_tab(self, key: str) -> None:
        if key not in self.tab_frames:
            return
        for name, btn in self.nav_buttons.items():
            btn.set_selected(name == key)
        self.tab_frames[key].tkraise()
        if key == "accounts":
            self.page_title_var.set("账号管理")
            self.page_subtitle_var.set("管理登录凭证、设备指纹与启用状态")
        else:
            self.page_title_var.set("定时与通知")
            self.page_subtitle_var.set("设置每日自动签到时间与推送渠道")

    # ------------------------------------------------------------------ save
    def _validate_schedule(self) -> str:
        value = self.schedule_var.get().strip() or DEFAULT_SCHEDULE
        match = re.fullmatch(r"(\d{1,2}):(\d{2})", value)
        if not match or not (0 <= int(match.group(1)) <= 23 and 0 <= int(match.group(2)) <= 59):
            self._switch_tab("schedule")
            self._show_save_hint("时间格式应为 HH:MM，例如 10:08", self.p["danger"], timeout=3600)
            self.schedule_field.focus_entry()
            return ""
        return f"{int(match.group(1)):02d}:{int(match.group(2)):02d}"

    def _missing_notify_field(self) -> str | None:
        if not self.notify_enabled_var.get():
            return None
        keys = self.NOTIFY_FIELDS.get(self.notify_type, ())
        for key, label in keys:
            if not self.notify_vars[key].get().strip():
                return label
        return None

    def _save(self) -> None:
        self._store_form()
        schedule_time_value = self._validate_schedule()
        if not schedule_time_value:
            return
        missing = self._missing_notify_field()
        if missing:
            self._switch_tab("schedule")
            self._show_save_hint(f"请先填写 {missing}", self.p["danger"], timeout=3600)
            for key, label in self.NOTIFY_FIELDS[self.notify_type]:
                if label == missing:
                    self.notify_fields[key].focus_entry()
                    break
            return

        self.cfg["schedule"]["time"] = schedule_time_value
        notify = dict(self.cfg.get("notify") or {})
        notify["enabled"] = bool(self.notify_enabled_var.get())
        notify["type"] = self.notify_type
        for key, var in self.notify_vars.items():
            value = var.get().strip()
            if value:
                notify[key] = value
            else:
                notify.pop(key, None)
        self.cfg["notify"] = notify
        try:
            save_config(self.cfg)
        except OSError as exc:
            toast.show_toast("Qoder 自动签到", f"配置写入失败: {exc}")
            return
        toast.show_toast("Qoder 自动签到", "配置已保存")
        self._refresh_accounts()
        self._refresh_status()
        self._sync_checkin_state()
        self._show_save_hint("已保存", self.p["mint"], timeout=2200)
        if self.on_saved:
            self.on_saved()

    def _show_save_hint(self, text: str, color: str, timeout: int = 2200) -> None:
        if self._saved_job:
            try:
                self.win.after_cancel(self._saved_job)
            except Exception:
                pass
            self._saved_job = None
        self.save_hint_label.configure(text=text, fg=color)

        def reset():
            self._saved_job = None
            try:
                if self.win.winfo_exists():
                    self.save_hint_label.configure(text="修改后点击保存写入 config.json", fg=self.p["ink3"])
            except Exception:
                pass

        self._saved_job = self.win.after(timeout, reset)

    def _open_logs(self) -> None:
        LOG_DIR.mkdir(parents=True, exist_ok=True)
        os.startfile(LOG_DIR)  # noqa: S606 - Windows 资源管理器打开

    def _close(self) -> None:
        for job in (self._poll_job, self._saved_job):
            if job:
                try:
                    self.win.after_cancel(job)
                except Exception:
                    pass
        self.win.destroy()
