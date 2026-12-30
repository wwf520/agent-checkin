"""Lucian UX/UI Prompt design tokens and Tk components for the desktop app.

Ported visual language: https://github.com/Seokwoooo/lucian-uxui-prompt (MIT License, (c) 2026 Seokwoooo)
Elements referenced: #025 notched field, #001 liquid glass button, #433 switch,
#289 display settings panel. Colors come from the --ux-* light/dark tokens.
"""
from __future__ import annotations

import math
import os
import tkinter as tk
import tkinter.font as tkfont

THEMES = {
    "light": {
        "page": "#F4F2EE",
        "surface": "#FFFFFF",
        "surface2": "#F5F3EF",
        "surface3": "#EAE7E1",
        "ink": "#16151B",
        "ink2": "#57535F",
        "ink3": "#6F6C76",
        "line": "#E8E5DF",
        "line2": "#D8D5CF",
        "accent": "#6452E3",
        "accent2": "#2571B1",
        "accent_soft": "#EDEAFF",
        "accent_ink": "#FFFFFF",
        "mint": "#0E7D5B",
        "mint_soft": "#E3F5EF",
        "warn": "#A75A17",
        "warn_soft": "#FBF0E5",
        "danger": "#C3344C",
        "danger_soft": "#FBEAED",
        "grad": ("#745CF1", "#3373D4", "#16846F"),
        "shadow": "#E2DFD9",
    },
    "dark": {
        "page": "#07080D",
        "surface": "#13141C",
        "surface2": "#1A1B25",
        "surface3": "#252632",
        "ink": "#F4F0E8",
        "ink2": "#ACA9A3",
        "ink3": "#868486",
        "line": "#26272E",
        "line2": "#393A40",
        "accent": "#B7A4FF",
        "accent2": "#7DB4FF",
        "accent_soft": "#2C2A3E",
        "accent_ink": "#0B0C12",
        "mint": "#7EE8C0",
        "mint_soft": "#223233",
        "warn": "#FFB26B",
        "warn_soft": "#342A27",
        "danger": "#FF7D8C",
        "danger_soft": "#34232C",
        "grad": ("#B7A4FF", "#7DB4FF", "#A5F2D3"),
        "shadow": "#020308",
    },
}

_BODY_FAMILY = "Microsoft YaHei UI"
_MONO_FAMILY = "Consolas"


def resolve_palette(preference: str | None = None) -> dict:
    pref = (os.environ.get("AGENTCHECKIN_THEME") or preference or "").strip().lower()
    if pref not in ("light", "dark"):
        pref = _system_theme()
    palette = dict(THEMES[pref])
    palette["name"] = pref
    return palette


def _system_theme() -> str:
    try:
        import winreg

        with winreg.OpenKey(
            winreg.HKEY_CURRENT_USER,
            r"Software\Microsoft\Windows\CurrentVersion\Themes\Personalize",
        ) as key:
            value, _ = winreg.QueryValueEx(key, "AppsUseLightTheme")
            return "light" if value else "dark"
    except Exception:
        return "light"


def reduced_motion() -> bool:
    env = (os.environ.get("AGENTCHECKIN_REDUCED_MOTION") or "").strip().lower()
    if env in ("1", "true", "yes"):
        return True
    if env in ("0", "false", "no"):
        return False
    try:
        import winreg

        with winreg.OpenKey(winreg.HKEY_CURRENT_USER, r"Control Panel\Desktop\WindowMetrics") as key:
            value, _ = winreg.QueryValueEx(key, "MinAnimate")
            return str(value) != "1"
    except Exception:
        return False


def init_fonts(root: tk.Misc | None = None) -> None:
    global _BODY_FAMILY, _MONO_FAMILY
    if root is None:
        return
    try:
        families = set(tkfont.families(root))
    except Exception:
        return
    for candidate in ("Microsoft YaHei UI", "Microsoft YaHei", "PingFang SC", "Segoe UI", "Noto Sans CJK SC"):
        if candidate in families:
            _BODY_FAMILY = candidate
            break
    for candidate in ("Consolas", "Cascadia Mono", "SF Mono", "Courier New"):
        if candidate in families:
            _MONO_FAMILY = candidate
            break


def font(size: int = 10, weight: str = "normal", mono: bool = False):
    return (_MONO_FAMILY if mono else _BODY_FAMILY, int(size), weight)


def center_window(win: tk.Misc, width: int, height: int) -> None:
    try:
        win.update_idletasks()
        sw, sh = win.winfo_screenwidth(), win.winfo_screenheight()
        x = max(0, (sw - width) // 2)
        y = max(0, (sh - height) // 2 - 16)
        win.geometry(f"{width}x{height}+{x}+{y}")
    except Exception:
        win.geometry(f"{width}x{height}")


def _rgb(color: str) -> tuple[int, int, int]:
    color = color.lstrip("#")
    return tuple(int(color[i : i + 2], 16) for i in (0, 2, 4))


def _hex(rgb: tuple[float, float, float]) -> str:
    return "#%02x%02x%02x" % tuple(max(0, min(255, int(round(v)))) for v in rgb)


def mix(c1: str, c2: str, t: float) -> str:
    t = max(0.0, min(1.0, t))
    a, b = _rgb(c1), _rgb(c2)
    return _hex(tuple(a[i] + (b[i] - a[i]) * t for i in range(3)))


def lighten(color: str, t: float) -> str:
    return mix(color, "#FFFFFF", t)


def darken(color: str, t: float) -> str:
    return mix(color, "#000000", t)


def _bg_of(widget: tk.Misc, fallback: str = "#F4F2EE") -> str:
    try:
        return str(widget.cget("bg"))
    except Exception:
        return fallback


def fill_round_rect(canvas: tk.Canvas, x1, y1, x2, y2, radius, fill, tags=()) -> None:
    if x2 <= x1 or y2 <= y1:
        return
    r = max(0.0, min(float(radius), (x2 - x1) / 2, (y2 - y1) / 2))
    if r <= 0.5:
        canvas.create_rectangle(x1, y1, x2, y2, fill=fill, outline="", tags=tags)
        return
    canvas.create_rectangle(x1 + r, y1, x2 - r, y2, fill=fill, outline="", tags=tags)
    canvas.create_rectangle(x1, y1 + r, x2, y2 - r, fill=fill, outline="", tags=tags)
    canvas.create_oval(x1, y1, x1 + 2 * r, y1 + 2 * r, fill=fill, outline="", tags=tags)
    canvas.create_oval(x2 - 2 * r, y1, x2, y1 + 2 * r, fill=fill, outline="", tags=tags)
    canvas.create_oval(x1, y2 - 2 * r, x1 + 2 * r, y2, fill=fill, outline="", tags=tags)
    canvas.create_oval(x2 - 2 * r, y2 - 2 * r, x2, y2, fill=fill, outline="", tags=tags)


def draw_bordered_round_rect(canvas: tk.Canvas, x1, y1, x2, y2, radius, fill, border, width=1, tags=()) -> None:
    if width > 0:
        fill_round_rect(canvas, x1, y1, x2, y2, radius, border, tags=tags)
        w = float(width)
        fill_round_rect(
            canvas, x1 + w, y1 + w, x2 - w, y2 - w, max(1.0, radius - w), fill, tags=tags
        )
    else:
        fill_round_rect(canvas, x1, y1, x2, y2, radius, fill, tags=tags)


def _grad_color(stops: tuple[str, str, str], t: float) -> str:
    t = max(0.0, min(1.0, t))
    if t <= 0.55:
        return mix(stops[0], stops[1], t / 0.55)
    return mix(stops[1], stops[2], (t - 0.55) / 0.45)


def draw_gradient_round_rect(canvas: tk.Canvas, x1, y1, x2, y2, radius, stops, tags=()) -> None:
    x1i, x2i = int(math.floor(x1)), int(math.ceil(x2))
    height = y2 - y1
    r = max(0.0, min(float(radius), (x2 - x1) / 2, height / 2))
    for px in range(x1i, x2i + 1):
        t = (px - x1) / max(1.0, (x2 - x1))
        color = _grad_color(stops, t)
        if px < x1 + r:
            dx = (x1 + r) - px
            dy = r - math.sqrt(max(0.0, r * r - dx * dx))
        elif px > x2 - r:
            dx = px - (x2 - r)
            dy = r - math.sqrt(max(0.0, r * r - dx * dx))
        else:
            dy = 0.0
        top, bottom = y1 + dy, y2 - dy
        if bottom >= top:
            canvas.create_line(px, top, px, bottom, fill=color, width=1, tags=tags)


class RoundedPanel(tk.Canvas):
    def __init__(
        self,
        parent,
        palette: dict,
        *,
        fill: str | None = None,
        border: str | None = None,
        radius: int = 22,
        padding: int = 14,
        bg: str | None = None,
        height: int = 100,
        width: int | None = None,
    ) -> None:
        bg = bg or palette["page"]
        super().__init__(parent, bg=bg, highlightthickness=0, bd=0, height=height, width=width or 1)
        self._requested_width = width
        self.palette = palette
        self.fill = fill or palette["surface"]
        self.border = border or palette["line"]
        self.radius = radius
        self.padding = padding
        self.body = tk.Frame(self, bg=self.fill)
        self._win = self.create_window(padding, padding, anchor="nw", window=self.body)
        self.bind("<Configure>", self._redraw)

    def _redraw(self, _event=None) -> None:
        w, h = self.winfo_width(), self.winfo_height()
        if w <= 2 or h <= 2:
            return
        self.delete("panelbg")
        draw_bordered_round_rect(self, 1, 1, w - 2, h - 2, self.radius, self.fill, self.border, 1, tags=("panelbg",))
        self.tag_lower("panelbg")
        self.coords(self._win, self.padding, self.padding)
        self.itemconfigure(
            self._win, width=max(1, w - 2 * self.padding), height=max(1, h - 2 * self.padding)
        )


class RoundButton(tk.Canvas):
    def __init__(
        self,
        parent,
        palette: dict,
        text: str,
        command=None,
        *,
        variant: str = "ghost",
        width: int = 120,
        height: int = 38,
        font_size: int = 10,
        radius: int | None = None,
        bg: str | None = None,
        selected: bool = False,
    ) -> None:
        self._bg = bg or _bg_of(parent)
        super().__init__(
            parent,
            width=width,
            height=height,
            bg=self._bg,
            highlightthickness=0,
            bd=0,
            takefocus=1,
            cursor="hand2",
        )
        self.palette = palette
        self._text = text
        self._command = command
        self._variant = variant
        self._font_size = font_size
        self._radius = radius if radius is not None else (max(10, (height - 4) // 2) if variant == "primary" else 12)
        self._selected = selected
        self._disabled = False
        self._hover = False
        self._pressed = False
        self._focus = False
        self.bind("<Configure>", lambda _e: self._draw())
        self.bind("<Enter>", self._on_enter)
        self.bind("<Leave>", self._on_leave)
        self.bind("<ButtonPress-1>", self._on_press)
        self.bind("<ButtonRelease-1>", self._on_release)
        self.bind("<FocusIn>", self._on_focus_in)
        self.bind("<FocusOut>", self._on_focus_out)
        self.bind("<Return>", lambda _e: self.invoke())
        self.bind("<KeyPress-space>", lambda _e: self.invoke())
        self.bind("<Button-1>", self._focus_click)

    def _focus_click(self, _event=None):
        try:
            self.focus_set()
        except Exception:
            pass

    def _on_enter(self, _e=None):
        self._hover = True
        self._draw()

    def _on_leave(self, _e=None):
        self._hover = False
        self._pressed = False
        self._draw()

    def _on_press(self, _e=None):
        if self._disabled:
            return
        self._pressed = True
        self._draw()

    def _on_release(self, event=None):
        if self._disabled or not self._pressed:
            self._pressed = False
            return
        self._pressed = False
        inside = True
        if event is not None:
            inside = 0 <= event.x <= self.winfo_width() and 0 <= event.y <= self.winfo_height()
        self._draw()
        if inside:
            self.invoke()

    def _on_focus_in(self, _e=None):
        self._focus = True
        self._draw()

    def _on_focus_out(self, _e=None):
        self._focus = False
        self._draw()

    def invoke(self):
        if self._disabled or self._command is None:
            return
        self._command()

    def set_text(self, text: str) -> None:
        if text != self._text:
            self._text = text
            self._draw()

    def set_disabled(self, disabled: bool) -> None:
        self._disabled = bool(disabled)
        self.configure(cursor="arrow" if disabled else "hand2")
        self._draw()

    def set_selected(self, selected: bool) -> None:
        if selected != self._selected:
            self._selected = bool(selected)
            self._draw()

    def _shape(self, x1, y1, x2, y2, r):
        p = self.palette
        variant = self._variant
        hover = self._hover and not self._disabled
        pressed = self._pressed and not self._disabled
        if variant == "primary":
            stops = p["grad"]
            text = p["accent_ink"]
            if self._disabled:
                stops = tuple(mix(c, p["surface"], 0.55) for c in stops)
                text = p["ink3"]
            elif pressed:
                stops = tuple(darken(c, 0.08) for c in stops)
            elif hover:
                stops = tuple(lighten(c, 0.12) for c in stops)
            draw_gradient_round_rect(self, x1, y1, x2, y2, r, stops, tags=("shape",))
            return text
        if variant == "ink":
            fill = p["ink"]
            border = p["ink"]
            text = p["page"]
            if self._disabled:
                fill = mix(p["ink"], p["surface"], 0.55)
                border = fill
                text = p["ink3"]
            elif pressed:
                fill = darken(p["ink"], 0.1)
                border = fill
            elif hover:
                fill = mix(p["ink"], p["accent"], 0.18)
                border = fill
        elif variant == "soft":
            fill = p["accent_soft"]
            border = p["accent_soft"]
            text = p["accent"]
            if self._disabled:
                text = p["ink3"]
                fill = border = mix(p["accent_soft"], p["surface"], 0.5)
            elif pressed:
                fill = border = mix(p["accent_soft"], p["accent"], 0.14)
            elif hover:
                fill = border = mix(p["accent_soft"], p["accent"], 0.07)
        elif variant == "danger":
            fill = p["danger_soft"]
            border = p["danger_soft"]
            text = p["danger"]
            if self._disabled:
                text = p["ink3"]
                fill = border = mix(p["danger_soft"], p["surface"], 0.5)
            elif pressed:
                fill = border = mix(p["danger_soft"], p["danger"], 0.16)
            elif hover:
                fill = border = mix(p["danger_soft"], p["danger"], 0.08)
        elif variant == "outline":
            fill = p["surface2"] if hover else p["surface"]
            border = p["line2"]
            text = p["ink3"] if self._disabled else p["ink"]
            if pressed:
                fill = p["surface3"]
        elif variant == "choice":
            if self._selected:
                fill = p["accent_soft"]
                border = p["accent"]
                text = p["accent"]
            else:
                fill = p["surface2"] if hover else p["surface"]
                border = p["line2"]
                text = p["ink3"] if self._disabled else p["ink2"]
        else:  # ghost
            fill = p["surface2"] if hover else self._bg
            border = fill
            text = p["ink3"] if self._disabled else (p["ink"] if hover else p["ink2"])
            if pressed:
                fill = border = p["surface3"]
        draw_bordered_round_rect(self, x1, y1, x2, y2, r, fill, border, 1, tags=("shape",))
        return text

    def _draw(self) -> None:
        w, h = self.winfo_width(), self.winfo_height()
        if w <= 6 or h <= 6:
            return
        self.delete("all")
        m = 2
        if self._focus and not self._disabled:
            fill_round_rect(self, 0, 0, w - 1, h - 1, self._radius + 2, self.palette["accent"], tags=("ring",))
            fill_round_rect(self, 2, 2, w - 3, h - 3, max(2, self._radius), self._bg, tags=("ring",))
        x1, y1, x2, y2 = m, m, w - 1 - m, h - 1 - m
        text_color = self._shape(x1, y1, x2, y2, self._radius)
        self.create_text(
            (x1 + x2) / 2,
            (y1 + y2) / 2,
            text=self._text,
            fill=text_color,
            font=font(self._font_size, "bold"),
            tags=("label",),
        )


class NavButton(tk.Canvas):
    def __init__(self, parent, palette: dict, text: str, command=None, *, width: int = 192, height: int = 40, bg: str | None = None):
        self._bg = bg or _bg_of(parent)
        super().__init__(parent, width=width, height=height, bg=self._bg, highlightthickness=0, bd=0, takefocus=1, cursor="hand2")
        self.palette = palette
        self._text = text
        self._command = command
        self._selected = False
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

    def set_selected(self, selected: bool) -> None:
        if selected != self._selected:
            self._selected = bool(selected)
            self._draw()

    def _draw(self) -> None:
        w, h = self.winfo_width(), self.winfo_height()
        if w <= 4 or h <= 4:
            return
        self.delete("all")
        p = self.palette
        if self._focus:
            draw_bordered_round_rect(self, 0, 0, w - 1, h - 1, 14, self._bg, p["accent"], 2, tags=("focus",))
        fill = p["accent_soft"] if self._selected else (p["surface2"] if self._hover else self._bg)
        border = p["accent_soft"] if self._selected else fill
        draw_bordered_round_rect(self, 2, 2, w - 3, h - 3, 12, fill, border, 1, tags=("nav",))
        self.create_oval(12, h / 2 - 3, 18, h / 2 + 3, fill=p["accent"] if self._selected else p["line2"], outline="")
        self.create_text(
            28,
            h / 2,
            anchor="w",
            text=self._text,
            fill=p["accent"] if self._selected else p["ink2"],
            font=font(10, "bold" if self._selected else "normal"),
        )


class Pill(tk.Canvas):
    def __init__(self, parent, palette: dict, text: str = "", *, bg: str | None = None, fill: str | None = None, fg: str | None = None, height: int = 26, font_size: int = 9):
        self._bg = bg or _bg_of(parent)
        super().__init__(parent, width=60, height=height, bg=self._bg, highlightthickness=0, bd=0)
        self.palette = palette
        self._height = height
        self._font_size = font_size
        self._fill = fill or palette["accent_soft"]
        self._fg = fg or palette["accent"]
        self.set(text)

    def set(self, text: str, fill: str | None = None, fg: str | None = None) -> None:
        if fill is not None:
            self._fill = fill
        if fg is not None:
            self._fg = fg
        self._text = text
        f = tkfont.Font(family=font(self._font_size, "bold")[0], size=self._font_size, weight="bold")
        w = max(44, f.measure(text) + 24)
        self.configure(width=w, height=self._height)
        self.delete("all")
        fill_round_rect(self, 1, 1, w - 1, self._height - 1, (self._height - 2) / 2, self._fill, tags=("pill",))
        self.create_text(w / 2, self._height / 2, text=text, fill=self._fg, font=font(self._font_size, "bold"))


class Field(tk.Frame):
    def __init__(
        self,
        parent,
        palette: dict,
        label: str,
        textvariable=None,
        *,
        bg: str | None = None,
        show: str = "",
        width: int = 200,
        height: int = 40,
        font_size: int = 10,
        mono: bool = False,
        trailing_text: str | None = None,
        trailing_command=None,
    ):
        bg = bg or _bg_of(parent)
        super().__init__(parent, bg=bg)
        self.palette = palette
        self._bg = bg
        self._height = height
        self._radius = 12
        self._focus = False
        self._disabled = False
        self._trailing_text = trailing_text
        self._trailing_command = trailing_command
        self._label_widget = tk.Label(
            self, text=label, bg=bg, fg=palette["ink2"], font=font(9, "normal"), anchor="w"
        )
        self._label_widget.pack(fill="x", pady=(0, 4))
        self.canvas = tk.Canvas(self, bg=bg, height=height, width=width, highlightthickness=0, bd=0)
        self.canvas.pack(fill="x")
        self.var = textvariable or tk.StringVar(master=self)
        self.entry = tk.Entry(
            self.canvas,
            textvariable=self.var,
            bg=palette["surface"],
            fg=palette["ink"],
            insertbackground=palette["ink"],
            disabledbackground=palette["surface2"],
            disabledforeground=palette["ink3"],
            selectbackground=palette["accent"],
            selectforeground=palette["accent_ink"],
            relief="flat",
            bd=0,
            highlightthickness=0,
            font=font(font_size, "normal", mono=mono),
            show=show,
        )
        self._entry_win = self.canvas.create_window(12, height // 2, anchor="w", window=self.entry)
        if trailing_text:
            self._trailing_id = self.canvas.create_text(
                0, height // 2, anchor="e", text=trailing_text, fill=palette["accent"],
                font=font(9, "bold"), tags=("trailing",),
            )
            self.canvas.tag_bind("trailing", "<Button-1>", self._trailing_clicked)
        else:
            self._trailing_id = None
        self.canvas.bind("<Configure>", lambda _e: self._redraw())
        self.canvas.bind("<Button-1>", lambda _e: self.focus_entry())
        self.entry.bind("<FocusIn>", self._on_focus_in)
        self.entry.bind("<FocusOut>", self._on_focus_out)

    def _on_focus_in(self, _e=None):
        self._focus = True
        self._redraw()

    def _on_focus_out(self, _e=None):
        self._focus = False
        self._redraw()

    def focus_entry(self):
        if not self._disabled:
            try:
                self.entry.focus_set()
            except Exception:
                pass

    def set_enabled(self, enabled: bool) -> None:
        self._disabled = not enabled
        try:
            self.entry.configure(state="normal" if enabled else "disabled")
        except Exception:
            pass
        self._redraw()

    def set_show(self, show: str) -> None:
        try:
            self.entry.configure(show=show)
        except Exception:
            pass

    def set_trailing_text(self, text: str) -> None:
        self._trailing_text = text
        if self._trailing_id is not None:
            try:
                self.canvas.itemconfigure(self._trailing_id, text=text)
            except Exception:
                pass

    def _trailing_clicked(self, _event=None):
        if not self._disabled and self._trailing_command:
            self._trailing_command()

    def _redraw(self):
        w, h = self.canvas.winfo_width(), self.canvas.winfo_height()
        if w <= 4 or h <= 4:
            return
        p = self.palette
        self.canvas.delete("box")
        border = p["accent"] if (self._focus and not self._disabled) else p["line2"]
        width = 2 if (self._focus and not self._disabled) else 1
        fill = p["surface"] if not self._disabled else p["surface2"]
        draw_bordered_round_rect(self.canvas, 1, 1, w - 2, h - 2, self._radius, fill, border, width, tags=("box",))
        self.canvas.tag_lower("box")
        self.canvas.coords(self._entry_win, 12, h / 2)
        if self._trailing_id is not None:
            self.canvas.coords(self._trailing_id, w - 12, h / 2)
            self.canvas.itemconfigure(
                self._trailing_id, fill=p["ink3"] if self._disabled else p["accent"]
            )
            self.canvas.tag_raise(self._trailing_id)
            self.canvas.itemconfigure(self._entry_win, width=max(20, w - 92))
        else:
            self.canvas.itemconfigure(self._entry_win, width=max(20, w - 24))
        self._label_widget.configure(
            fg=p["ink3"] if self._disabled else (p["accent"] if self._focus else p["ink2"])
        )


class RoundSwitch(tk.Canvas):
    def __init__(self, parent, palette: dict, variable=None, command=None, *, bg: str | None = None, width: int = 56, height: int = 32):
        self._bg = bg or _bg_of(parent)
        super().__init__(parent, width=width, height=height, bg=self._bg, highlightthickness=0, bd=0, takefocus=1, cursor="hand2")
        self.palette = palette
        self.variable = variable or tk.BooleanVar(master=self)
        self._command = command
        self._disabled = False
        self._focus = False
        self._hover = False
        self._pos = 1.0 if self.variable.get() else 0.0
        self.bind("<Configure>", lambda _e: self._draw())
        self.bind("<Button-1>", self._click)
        self.bind("<Return>", lambda _e: self.toggle())
        self.bind("<KeyPress-space>", lambda _e: self.toggle())
        self.bind("<FocusIn>", lambda _e: self._set_focus(True))
        self.bind("<FocusOut>", lambda _e: self._set_focus(False))
        self.bind("<Enter>", lambda _e: self._set_hover(True))
        self.bind("<Leave>", lambda _e: self._set_hover(False))

    def _set_focus(self, value):
        self._focus = value
        self._draw()

    def _set_hover(self, value):
        self._hover = value
        self._draw()

    def _click(self, _e=None):
        try:
            self.focus_set()
        except Exception:
            pass
        self.toggle()

    def get(self) -> bool:
        return bool(self.variable.get())

    def set(self, value: bool) -> None:
        self.variable.set(bool(value))
        self._pos = 1.0 if value else 0.0
        self._draw()

    def set_disabled(self, disabled: bool) -> None:
        self._disabled = bool(disabled)
        self.configure(cursor="arrow" if disabled else "hand2")
        self._draw()

    def toggle(self):
        if self._disabled:
            return
        value = not bool(self.variable.get())
        self.variable.set(value)
        self._animate_to(1.0 if value else 0.0)
        if self._command:
            self._command()

    def _animate_to(self, target: float):
        if reduced_motion():
            self._pos = target
            self._draw()
            return
        start = self._pos
        steps = 8

        def step(i: int):
            if not self.winfo_exists():
                return
            t = i / steps
            self._pos = start + (target - start) * (1 - (1 - t) ** 3)
            self._draw()
            if i < steps:
                self.after(16, lambda: step(i + 1))
            else:
                self._pos = target
                self._draw()

        step(1)

    def _draw(self):
        w, h = self.winfo_width(), self.winfo_height()
        if w <= 4 or h <= 4:
            return
        self.delete("all")
        p = self.palette
        m = 2
        if self._focus:
            fill_round_rect(self, 0, 0, w - 1, h - 1, (h - 1) / 2, p["accent"], tags=("ring",))
            fill_round_rect(self, 2, 2, w - 3, h - 3, (h - 3) / 2, self._bg, tags=("ring",))
            m = 3
        x1, y1, x2, y2 = m, m, w - 1 - m, h - 1 - m
        r = (y2 - y1) / 2
        checked = bool(self.variable.get())
        track = p["accent"] if checked else p["surface3"]
        if self._disabled:
            track = mix(track, self._bg, 0.55)
        if self._hover and not self._disabled and not checked:
            track = p["surface3"]
            track = mix(track, p["line2"], 0.35)
        fill_round_rect(self, x1, y1, x2, y2, r, track, tags=("track",))
        kd = (y2 - y1) - 6
        left = x1 + 3
        right = x2 - 3 - kd
        cx = left + (right - left) * self._pos + kd / 2
        cy = (y1 + y2) / 2
        knob_fill = "#FFFFFF" if not self._disabled else mix("#FFFFFF", self._bg, 0.4)
        self.create_oval(cx - kd / 2, cy - kd / 2 + 1, cx + kd / 2, cy + kd / 2 + 1, fill=mix(track, "#000000", 0.28), outline="", tags=("knob",))
        self.create_oval(cx - kd / 2, cy - kd / 2, cx + kd / 2, cy + kd / 2, fill=knob_fill, outline="", tags=("knob",))


class ScrollFrame(tk.Frame):
    def __init__(self, parent, palette: dict, *, bg: str | None = None, height: int = 200):
        bg = bg or palette["surface"]
        super().__init__(parent, bg=bg)
        self.palette = palette
        self._bg = bg
        self.canvas = tk.Canvas(self, bg=bg, highlightthickness=0, bd=0, height=height)
        self.canvas.pack(side="left", fill="both", expand=True)
        self.vbar = tk.Scrollbar(
            self,
            orient="vertical",
            command=self.canvas.yview,
            bg=palette["surface3"],
            troughcolor=bg,
            activebackground=palette["line2"],
            relief="flat",
            bd=0,
            width=8,
            highlightthickness=0,
        )
        self.vbar.pack(side="right", fill="y")
        self.canvas.configure(yscrollcommand=self.vbar.set)
        self.inner = tk.Frame(self.canvas, bg=bg)
        self._win = self.canvas.create_window((0, 0), window=self.inner, anchor="nw")
        self.inner.bind("<Configure>", self._on_inner_configure)
        self.canvas.bind("<Configure>", self._on_canvas_configure)
        self.canvas.bind("<MouseWheel>", self._on_wheel)
        self.inner.bind("<MouseWheel>", self._on_wheel)

    def _on_inner_configure(self, _e=None):
        self.canvas.configure(scrollregion=self.canvas.bbox("all"))

    def _on_canvas_configure(self, event=None):
        if event is not None:
            self.canvas.itemconfigure(self._win, width=event.width)

    def _on_wheel(self, event):
        self.canvas.yview_scroll(int(-event.delta / 120), "units")

    def bind_wheel(self, widget):
        widget.bind("<MouseWheel>", self._on_wheel)

    def scroll_to_top(self):
        self.canvas.yview_moveto(0)


def brand_icon(parent, palette: dict, size: int = 34, bg: str | None = None) -> tk.Canvas:
    canvas = tk.Canvas(parent, width=size, height=size, bg=bg or _bg_of(parent), highlightthickness=0, bd=0)
    draw_bordered_round_rect(canvas, 1, 1, size - 1, size - 1, size * 0.28, palette["accent"], palette["accent"], 0, tags=("icon",))
    canvas.create_line(
        size * 0.30, size * 0.52, size * 0.44, size * 0.66, size * 0.72, size * 0.36,
        fill="#FFFFFF", width=max(2, int(size * 0.11)), capstyle=tk.ROUND, joinstyle=tk.ROUND,
        tags=("icon",),
    )
    return canvas
