// The app's terminal cell packer (client/native/terminal/TerminalVt.cpp, every client's) on a light and a dark theme:
// - light: text under 4.5:1 against its cell (Claude Code's dark-theme pick 177,185,249 and its notes 153,153,153,
//   faint ink, dark-theme white on the card, ink on a dark band) comes out at 4.5:1 or more, the pick still blue and
//   the notes still grey, faint still lighter than ink; colors that read already (ink, the palette's red, white on
//   the band) are untouched; text a program hid in its own background color stays hidden;
// - dark: every color exactly as the program gave it (faint the plain half-way mix);
// - a theme switch redraws with the new theme's rule.
// Built and run by scripts/test-ghosttyvt.sh.
#include "TerminalVt.h"
#include <cmath>
#include <cstdint>
#include <cstdio>
#include <cstring>
#include <map>
#include <string>
#include <vector>

static const uint32_t LIGHT16[16] = {0x161412, 0xb3372b, 0x3f7a33, 0x946112, 0x2c55c0, 0x80428f, 0x21787a, 0xd8d2c8,
                                     0xa6a9b0, 0xd24a3c, 0x4f9441, 0xb37a1a, 0x3d6be0, 0x9b56ab, 0x2a9396, 0xfbfaf7};
static const uint32_t DARK16[16] = {0x1d1b19, 0xe0685a, 0x8fbf7f, 0xe3b55f, 0x7aa2f7, 0xc49bd8, 0x6fc1c1, 0xd8d2c8,
                                    0x57514a, 0xff8a7a, 0xa8d898, 0xf2cb7c, 0x9ab6ff, 0xd9b2ea, 0x8ed8d8, 0xf4f0ea};
static const uint32_t INK = 0x131416, CARD = 0xffffff, DARK_FG = 0xf2f3f5, DARK_CARD = 0x1c1d20;

static std::vector<uint32_t> palette256(const uint32_t *sixteen) {
  std::vector<uint32_t> p(sixteen, sixteen + 16);
  const int steps[6] = {0, 95, 135, 175, 215, 255};
  for (int r = 0; r < 6; r++)
    for (int g = 0; g < 6; g++)
      for (int b = 0; b < 6; b++) p.push_back(uint32_t(steps[r] << 16 | steps[g] << 8 | steps[b]));
  for (int i = 0; i < 24; i++) { const uint32_t v = 8 + 10 * i; p.push_back(v << 16 | v << 8 | v); }
  return p;
}

static double linear(uint32_t c) { const double v = c / 255.0; return v <= 0.04045 ? v / 12.92 : std::pow((v + 0.055) / 1.055, 2.4); }
static double lum(uint32_t rgb) { return 0.2126 * linear(rgb >> 16 & 0xff) + 0.7152 * linear(rgb >> 8 & 0xff) + 0.0722 * linear(rgb & 0xff); }
static double ratio(uint32_t a, uint32_t b) { const double x = lum(a), y = lum(b); return (std::fmax(x, y) + 0.05) / (std::fmin(x, y) + 0.05); }
static int r_(uint32_t c) { return c >> 16 & 0xff; }
static int g_(uint32_t c) { return c >> 8 & 0xff; }
static int b_(uint32_t c) { return c & 0xff; }

struct Cell { uint32_t fg, bg; };

// The first run of each labeled word, by its text: "PICK" etc. are on row 0, each its own run.
static std::map<std::string, Cell> runs(MewlaVt *vt) {
  std::map<std::string, Cell> out;
  MewlaVtFrame frame{};
  if (!mewla_vt_frame(vt, true, &frame)) return out;
  size_t at = MEWLA_VT_HEADER;
  for (int32_t r = 0; r < frame.meta[6]; r++) {
    const int32_t runCount = frame.meta[at + 1];
    at += MEWLA_VT_ROW;
    for (int32_t k = 0; k < runCount; k++, at += MEWLA_VT_RUN) {
      std::string text;
      for (int32_t i = 0; i < frame.meta[at + 7]; i++) text.push_back(char(frame.text[frame.meta[at + 6] + i]));
      while (!text.empty() && text.back() == ' ') text.pop_back();
      while (!text.empty() && text.front() == ' ') text.erase(0, 1);
      if (!out.count(text)) out[text] = {uint32_t(frame.meta[at + 2]) & 0xffffff, uint32_t(frame.meta[at + 3]) & 0xffffff};
    }
  }
  return out;
}

static const char *SCREEN =
    "\x1b[38;2;177;185;249mPICK\x1b[0m \x1b[38;2;153;153;153mNOTE\x1b[0m \x1b[2mFAINT\x1b[0m INK "
    "\x1b[31mRED\x1b[0m \x1b[38;2;255;255;255mWHITE\x1b[0m\r\n"
    "\x1b[48;2;55;55;55mBANDINK\x1b[38;2;255;255;255mBANDWHITE\x1b[0m "
    "\x1b[38;2;10;20;30;48;2;10;20;30mHIDDEN\x1b[0m \x1b[7mINVERSE\x1b[0m \x1b[2;38;2;177;185;249mFAINTPICK\x1b[0m\r\n"
    "\x1b[90mGRAY\x1b[0m \x1b[48;5;8mPANEL\x1b[0m\r\n"
    // Fills keep their color (a block, a Powerline cap); a line keeps one that reads at 3:1 and gets 3:1 if not.
    "\x1b[38;2;255;230;100m\xe2\x96\x88\x1b[0m \x1b[38;2;166;227;161m\xee\x82\xb0\x1b[0m "
    "\x1b[38;2;136;136;136m\xe2\x94\x80\x1b[0m \x1b[38;2;220;220;220m\xe2\x94\x82\x1b[0m";

int main() {
  int failures = 0;
  auto check = [&](bool ok, const char *what, uint32_t got = 0) {
    if (!ok) { failures++; std::printf("terminal_vt_contrast: FAIL %s (got #%06x)\n", what, got); }
  };
  MewlaVt *vt = mewla_vt_create(80, 4);
  if (!vt) { std::puts("terminal_vt_contrast: create failed"); return 2; }
  const std::vector<uint32_t> light = palette256(LIGHT16), dark = palette256(DARK16);

  check(mewla_vt_set_theme(vt, INK, CARD, INK, light.data(), light.size()), "light theme");
  mewla_vt_write(vt, reinterpret_cast<const uint8_t *>(SCREEN), std::strlen(SCREEN));
  std::map<std::string, Cell> l = runs(vt);
  const char *words[] = {"PICK", "NOTE", "FAINT", "INK", "RED", "WHITE", "BANDINK", "BANDWHITE", "HIDDEN", "INVERSE", "FAINTPICK", "GRAY", "PANEL"};
  for (const char *w : words) check(l.count(w) == 1, w);
  if (failures) { mewla_vt_destroy(vt); return 1; }
  auto on = [&](const Cell &c) { return c.bg ? c.bg : CARD; };
  for (const char *w : {"PICK", "NOTE", "FAINT", "INK", "RED", "WHITE", "BANDINK", "BANDWHITE", "INVERSE", "FAINTPICK", "GRAY", "PANEL"}) {
    const Cell c = l[w];
    char what[80];
    std::snprintf(what, sizeof what, "light %s reads at 4.5:1 (%.2f)", w, ratio(c.fg, on(c)));
    check(ratio(c.fg, on(c)) >= 4.5, what, c.fg);
  }
  const uint32_t pick = l["PICK"].fg;
  check(b_(pick) > r_(pick) + 40 && b_(pick) > g_(pick) + 40, "light pick stays blue", pick);
  check(ratio(pick, CARD) < 6, "light pick moves only as far as it takes", pick);
  const uint32_t note = l["NOTE"].fg;
  check(std::abs(r_(note) - g_(note)) <= 2 && std::abs(g_(note) - b_(note)) <= 2, "light note stays grey", note);
  check(lum(l["FAINT"].fg) > lum(l["INK"].fg) + 0.05, "light faint stays lighter than ink", l["FAINT"].fg);
  check(l["INK"].fg == INK, "light ink untouched", l["INK"].fg);
  check(l["RED"].fg == 0xb3372b, "light palette red untouched", l["RED"].fg);
  check(l["BANDWHITE"].fg == 0xffffff && l["BANDWHITE"].bg == 0x373737, "light white on the band untouched", l["BANDWHITE"].fg);
  check(l["BANDINK"].bg == 0x373737 && lum(l["BANDINK"].fg) > lum(0x373737), "light ink on the band turns light, band kept", l["BANDINK"].fg);
  check(l["HIDDEN"].fg == l["HIDDEN"].bg, "light hidden text stays hidden", l["HIDDEN"].fg);
  check(l["PANEL"].bg == 0xa6a9b0 && l["PANEL"].fg == INK, "light bright-black panel is light, ink on it untouched", l["PANEL"].fg);
  check(lum(l["GRAY"].fg) > lum(INK) + 0.05, "light bright-black text is a grey, not ink", l["GRAY"].fg);
  // The glyph rows: keyed by their UTF-16 unit as a char (the label map keeps the low byte).
  std::map<std::string, Cell> glyph;
  for (auto &kv : l) if (kv.first.size() == 1) glyph[kv.first] = kv.second;
  auto unit = [](uint16_t u) { return std::string(1, char(u)); };
  check(glyph.count(unit(0x2588)) && glyph[unit(0x2588)].fg == 0xffe664, "light full block keeps its color", glyph[unit(0x2588)].fg);
  check(glyph.count(unit(0xE0B0)) && glyph[unit(0xE0B0)].fg == 0xa6e3a1, "light Powerline cap keeps its color", glyph[unit(0xE0B0)].fg);
  check(glyph.count(unit(0x2500)) && glyph[unit(0x2500)].fg == 0x888888, "light rule at 3.5:1 kept (lines need 3:1)", glyph[unit(0x2500)].fg);
  check(glyph.count(unit(0x2502)) && ratio(glyph[unit(0x2502)].fg, CARD) >= 3 && ratio(glyph[unit(0x2502)].fg, CARD) < 4,
        "light pale line drawn at 3:1", glyph[unit(0x2502)].fg);
  const uint32_t faintPick = l["FAINTPICK"].fg;
  check(b_(faintPick) > r_(faintPick) + 30, "light faint pick stays blue", faintPick);

  // Dark: as given.
  check(mewla_vt_set_theme(vt, DARK_FG, DARK_CARD, DARK_FG, dark.data(), dark.size()), "dark theme");
  std::map<std::string, Cell> d = runs(vt);
  check(d["PICK"].fg == 0xb1b9f9, "dark pick as given", d["PICK"].fg);
  check(d["NOTE"].fg == 0x999999, "dark note as given", d["NOTE"].fg);
  check(d["WHITE"].fg == 0xffffff, "dark white as given", d["WHITE"].fg);
  check(d["INK"].fg == DARK_FG, "dark default fg", d["INK"].fg);
  check(d["BANDINK"].fg == DARK_FG, "dark fg on the band as given", d["BANDINK"].fg);
  auto half = [](uint32_t a, uint32_t b) {
    return ((((a >> 16 & 0xff) + (b >> 16 & 0xff)) / 2) << 16) | ((((a >> 8 & 0xff) + (b >> 8 & 0xff)) / 2) << 8) | (((a & 0xff) + (b & 0xff)) / 2);
  };
  check(d["FAINT"].fg == half(DARK_FG, DARK_CARD), "dark faint is the half-way mix", d["FAINT"].fg);
  check(d["RED"].fg == 0xe0685a, "dark palette red", d["RED"].fg);

  // And back: the light rule again, not a stale dark answer.
  check(mewla_vt_set_theme(vt, INK, CARD, INK, light.data(), light.size()), "light theme again");
  std::map<std::string, Cell> again = runs(vt);
  check(again["PICK"].fg == pick && again["NOTE"].fg == note, "light again draws as light", again["PICK"].fg);

  mewla_vt_destroy(vt);
  std::printf("terminal_vt_contrast: %s (light pick #%06x %.2f:1, note #%06x %.2f:1, faint #%06x %.2f:1, faint pick #%06x %.2f:1)\n",
              failures ? "FAIL" : "ok", pick, ratio(pick, CARD), note, ratio(note, CARD), l["FAINT"].fg, ratio(l["FAINT"].fg, CARD),
              faintPick, ratio(faintPick, CARD));
  return failures ? 1 : 0;
}
