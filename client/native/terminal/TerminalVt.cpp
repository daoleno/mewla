// libghostty-vt behind TerminalVt.h, for both phones: the terminal, its render state and the
// compact cell runs the native renderers draw (Android TerminalView.kt, iOS TerminalView.swift).
#include "TerminalVt.h"

#include <algorithm>
#include <array>
#include <cmath>
#include <cstdio>
#include <cstdlib>
#include <string>
#include <string_view>
#include <vector>
#include <ghostty/vt.h>

#define LOGE(...) do { std::fprintf(stderr, "[TerminalVt] "); std::fprintf(stderr, __VA_ARGS__); std::fprintf(stderr, "\n"); } while (0)

// The core's scrollback is a byte budget, rounded up to whole pages: 10000 bytes
// keeps one page. Nothing reads it: the view renders the viewport, and history is
// the computer's, which the page hands the view (the same depth as the Android bridge).
static constexpr size_t kScrollbackMaxBytes = 10000;

struct MewlaVt {
    GhosttyTerminal terminal = nullptr;
    GhosttyRenderState render_state = nullptr;
    uint16_t cols = 0;
    uint16_t rows = 0;
    bool force_full = true;
    std::vector<int32_t> meta;
    std::u16string text;
    // The last text a program copied (OSC 52 and the like) until mewla_vt_take_clipboard,
    // and what that call handed out, valid until the next one.
    std::string clipboard;
    bool has_clipboard = false;
    std::string taken;
    // The key and mouse encoders (made on first use) and the bytes the last encode handed out.
    GhosttyKeyEncoder key_encoder = nullptr;
    GhosttyKeyEvent key_event = nullptr;
    GhosttyMouseEncoder mouse_encoder = nullptr;
    GhosttyMouseEvent mouse_event = nullptr;
    bool mouse_pressed = false;
    double cell_width = 1;
    double cell_height = 1;
    std::string encoded;
    // legible()'s answers by (fg, bg), direct-mapped: a screen holds few pairs. Key 0 is empty (fg is opaque, so never 0).
    struct Legible { uint64_t key; uint32_t fg; };
    std::array<Legible, 256> legible{};
};

// A program's clipboard write, during ghostty_terminal_vt_write: keep its first text
// representation for the view to take after the write, and answer.
static void onClipboardWrite(GhosttyTerminal, void* userdata, const GhosttyClipboardWrite* write)
{
    if (!write) {
        return;
    }
    auto* vt = static_cast<MewlaVt*>(userdata);
    GhosttyClipboardWriteReply reply = GHOSTTY_INIT_SIZED(GhosttyClipboardWriteReply);
    reply.result = GHOSTTY_CLIPBOARD_WRITE_RESULT_UNSUPPORTED;
    for (size_t i = 0; vt && write->contents && i < write->contents_len; i++) {
        const GhosttyClipboardContent& content = write->contents[i];
        const std::string mime = content.mime.ptr
            ? std::string(reinterpret_cast<const char*>(content.mime.ptr), content.mime.len)
            : std::string();
        if (mime.rfind("text/", 0) != 0) {
            continue;
        }
        vt->clipboard = content.data.ptr
            ? std::string(reinterpret_cast<const char*>(content.data.ptr), content.data.len)
            : std::string();
        vt->has_clipboard = true;
        reply.result = GHOSTTY_CLIPBOARD_WRITE_RESULT_SUCCESS;
        break;
    }
    if (write->reply) {
        write->reply(write, &reply);
    }
}

static GhosttyResult createTerminalInstance(uint16_t cols, uint16_t rows, GhosttyTerminal* out)
{
    // The headers this bridge was compiled against and the library linked in must
    // agree on the major version, or sized structs and enum values disagree.
    const char* libraryVersion = ghostty_version();
    if (!libraryVersion || std::atoi(libraryVersion) != GHOSTTY_VT_VERSION_MAJOR) {
        LOGE("libghostty-vt %s does not match headers %s",
            libraryVersion ? libraryVersion : "(unknown)", GHOSTTY_VT_VERSION);
        return GHOSTTY_INVALID_VALUE;
    }

    GhosttyResult res = ghostty_terminal_new(nullptr, out, cols, rows);
    if (res != GHOSTTY_SUCCESS) {
        return res;
    }
    const size_t scrollbackMaxBytes = kScrollbackMaxBytes;
    res = ghostty_terminal_set(*out, GHOSTTY_TERMINAL_OPT_SCROLLBACK_MAX_BYTES, &scrollbackMaxBytes);
    if (res != GHOSTTY_SUCCESS) {
        ghostty_terminal_free(*out);
        *out = nullptr;
    }
    return res;
}

static GhosttyColorRgb resolveEffectiveForeground(
    const GhosttyStyle& style,
    const GhosttyRenderStateColors& renderColors,
    bool hasResolvedFg,
    const GhosttyColorRgb& resolvedFg)
{
    if (style.fg_color.tag == GHOSTTY_STYLE_COLOR_PALETTE) {
        uint8_t paletteIndex = style.fg_color.value.palette;
        if ((style.flags & GHOSTTY_STYLE_FLAG_BOLD) && paletteIndex <= GHOSTTY_COLOR_NAMED_WHITE) {
            paletteIndex = static_cast<uint8_t>(paletteIndex + 8);
        }
        return renderColors.palette[paletteIndex];
    }
    if (style.fg_color.tag == GHOSTTY_STYLE_COLOR_RGB) {
        return style.fg_color.value.rgb;
    }
    return hasResolvedFg ? resolvedFg : renderColors.foreground;
}

static bool resolveStyleColor(const GhosttyStyleColor& color, const GhosttyRenderStateColors& colors, GhosttyColorRgb* out)
{
    switch (color.tag) {
        case GHOSTTY_STYLE_COLOR_PALETTE: *out = colors.palette[color.value.palette]; return true;
        case GHOSTTY_STYLE_COLOR_RGB: *out = color.value.rgb; return true;
        default: return false;
    }
}

static bool resolveEffectiveBackground(
    const GhosttyStyle& style,
    const GhosttyRenderStateColors& renderColors,
    bool hasResolvedBg,
    const GhosttyColorRgb& resolvedBg,
    GhosttyColorRgb* out)
{
    if (hasResolvedBg) {
        *out = resolvedBg;
        return true;
    }
    switch (style.bg_color.tag) {
        case GHOSTTY_STYLE_COLOR_PALETTE:
            *out = renderColors.palette[style.bg_color.value.palette];
            return true;
        case GHOSTTY_STYLE_COLOR_RGB:
            *out = style.bg_color.value.rgb;
            return true;
        case GHOSTTY_STYLE_COLOR_NONE:
        default:
            *out = renderColors.background;
            return false;
    }
}

static void clearRenderStateDirty(GhosttyRenderState renderState)
{
    GhosttyRenderStateDirty clean = GHOSTTY_RENDER_STATE_DIRTY_FALSE;
    ghostty_render_state_set(renderState, GHOSTTY_RENDER_STATE_OPT_DIRTY, &clean);

    GhosttyRenderStateRowIterator rowIterator = nullptr;
    if (ghostty_render_state_row_iterator_new(nullptr, &rowIterator) != GHOSTTY_SUCCESS || !rowIterator) {
        return;
    }
    if (ghostty_render_state_get(renderState, GHOSTTY_RENDER_STATE_DATA_ROW_ITERATOR, &rowIterator) == GHOSTTY_SUCCESS) {
        const bool cleanRow = false;
        while (ghostty_render_state_row_iterator_next(rowIterator)) {
            ghostty_render_state_row_set(rowIterator, GHOSTTY_RENDER_STATE_ROW_OPT_DIRTY, &cleanRow);
        }
    }
    ghostty_render_state_row_iterator_free(rowIterator);
}

static uint32_t roundPositivePixels(double value)
{
    if (!std::isfinite(value) || value <= 0) {
        return 1;
    }
    const long rounded = std::lround(value);
    return rounded > 0 ? static_cast<uint32_t>(rounded) : 1;
}

static uint32_t argbOf(const GhosttyColorRgb& c)
{
    return 0xff000000u | (uint32_t(c.r) << 16) | (uint32_t(c.g) << 8) | uint32_t(c.b);
}

static GhosttyColorRgb rgbOf(uint32_t value)
{
    GhosttyColorRgb c = {};
    c.r = static_cast<uint8_t>((value >> 16) & 0xff);
    c.g = static_cast<uint8_t>((value >> 8) & 0xff);
    c.b = static_cast<uint8_t>(value & 0xff);
    return c;
}

static void appendUtf16(std::u16string* out, uint32_t cp)
{
    if (cp < 0x10000) {
        out->push_back(char16_t(cp));
    } else {
        cp -= 0x10000;
        out->push_back(char16_t(0xD800 + (cp >> 10)));
        out->push_back(char16_t(0xDC00 + (cp & 0x3FF)));
    }
}

// Drawing hints for one row's runs (meta[first ...], `runs` of them; TerminalVt.h), from the cells as
// the VT grids them: the grid and the text stay as they are.
// - MEWLA_VT_EMOJI_WIDE: a one-cell cluster with VS16 or a keycap (an emoji the VT gives one cell, as
//   with grapheme clustering off) whose next cell is blank: drawn at full size across both cells.
// - MEWLA_VT_FLAG_HEAD / _TAIL: two adjacent regional indicators, paired from the left: the head draws
//   the flag across both runs' cells, the tail draws no glyph.
static void markDrawingHints(std::vector<int32_t>& meta, size_t first, int32_t runs, const std::u16string& text, int32_t cols)
{
    auto at = [&](int32_t k) { return first + size_t(k) * MEWLA_VT_RUN; };
    auto units = [&](int32_t k) { return std::u16string_view(text).substr(size_t(meta[at(k) + 6]), size_t(meta[at(k) + 7])); };
    auto regional = [&](int32_t k) {
        auto u = units(k);
        return (meta[at(k) + 4] & MEWLA_VT_CLUSTER) && u.size() == 2 && u[0] == 0xD83C && u[1] >= 0xDDE6 && u[1] <= 0xDDFF;
    };
    for (int32_t k = 0; k < runs; k++) {
        const size_t r = at(k);
        if (!(meta[r + 4] & MEWLA_VT_CLUSTER) || meta[r + 1] != 1) continue;
        auto u = units(k);
        if (u.find(char16_t(0xFE0F)) == std::u16string_view::npos && u.find(char16_t(0x20E3)) == std::u16string_view::npos) continue;
        const int32_t next = meta[r] + 1;
        if (next >= cols) continue;
        bool blank = true;
        if (k + 1 < runs && meta[at(k + 1)] == next) {
            // A kept run there (a background or a decoration) is blank only where its text is a space.
            auto v = units(k + 1);
            blank = !(meta[at(k + 1) + 4] & MEWLA_VT_CLUSTER) && !v.empty() && v[0] == u' ';
        }
        if (blank) meta[r + 4] |= MEWLA_VT_EMOJI_WIDE;
    }
    for (int32_t k = 0; k + 1 < runs; k++) {
        if (regional(k) && regional(k + 1) && meta[at(k + 1)] == meta[at(k)] + meta[at(k) + 1]) {
            meta[at(k) + 4] |= MEWLA_VT_FLAG_HEAD;
            meta[at(k + 1) + 4] |= MEWLA_VT_FLAG_TAIL;
            k++;
        }
    }
}

extern "C" MewlaVt* mewla_vt_create(uint16_t cols, uint16_t rows)
{
    if (cols == 0 || rows == 0) {
        return nullptr;
    }
    auto* vt = new MewlaVt();
    vt->cols = cols;
    vt->rows = rows;
    GhosttyResult res = createTerminalInstance(cols, rows, &vt->terminal);
    if (res != GHOSTTY_SUCCESS) {
        LOGE("ghostty_terminal_new failed: %d", res);
        delete vt;
        return nullptr;
    }
    res = ghostty_render_state_new(nullptr, &vt->render_state);
    if (res != GHOSTTY_SUCCESS) {
        LOGE("ghostty_render_state_new failed: %d", res);
        ghostty_terminal_free(vt->terminal);
        delete vt;
        return nullptr;
    }
    // OSC 52 and the other clipboard writes reach the view; a failure here only loses copying.
    if (ghostty_terminal_set(vt->terminal, GHOSTTY_TERMINAL_OPT_USERDATA, vt) != GHOSTTY_SUCCESS ||
        ghostty_terminal_set(vt->terminal, GHOSTTY_TERMINAL_OPT_CLIPBOARD_WRITE, reinterpret_cast<const void*>(&onClipboardWrite)) != GHOSTTY_SUCCESS) {
        LOGE("clipboard write callback not set");
    }
    return vt;
}

extern "C" bool mewla_vt_take_clipboard(MewlaVt* vt, const uint8_t** data, size_t* length)
{
    *data = nullptr;
    *length = 0;
    if (!vt->has_clipboard) {
        return false;
    }
    vt->has_clipboard = false;
    vt->taken.swap(vt->clipboard);
    vt->clipboard.clear();
    *data = reinterpret_cast<const uint8_t*>(vt->taken.data());
    *length = vt->taken.size();
    return true;
}

extern "C" bool mewla_vt_paste(MewlaVt* vt, const uint8_t* data, size_t length, const uint8_t** out, size_t* outLength)
{
    *out = nullptr;
    *outLength = 0;
    if (!data || length == 0) {
        return false;
    }
    GhosttyTerminalModeConfig mode{GHOSTTY_MODE_BRACKETED_PASTE, false};
    ghostty_terminal_get(vt->terminal, GHOSTTY_TERMINAL_DATA_MODE, &mode);
    std::string text(reinterpret_cast<const char*>(data), length);
    size_t needed = 0;
    if (ghostty_paste_encode(text.data(), text.size(), mode.value, nullptr, 0, &needed) != GHOSTTY_OUT_OF_SPACE && needed == 0) {
        return false;
    }
    vt->taken.assign(needed, '\0');
    size_t written = 0;
    if (ghostty_paste_encode(text.data(), text.size(), mode.value, reinterpret_cast<uint8_t*>(vt->taken.data()), needed, &written) != GHOSTTY_SUCCESS) {
        return false;
    }
    vt->taken.resize(written);
    *out = reinterpret_cast<const uint8_t*>(vt->taken.data());
    *outLength = written;
    return written > 0;
}

extern "C" void mewla_vt_destroy(MewlaVt* vt)
{
    if (!vt) {
        return;
    }
    ghostty_key_event_free(vt->key_event);
    ghostty_key_encoder_free(vt->key_encoder);
    ghostty_mouse_event_free(vt->mouse_event);
    ghostty_mouse_encoder_free(vt->mouse_encoder);
    ghostty_render_state_free(vt->render_state);
    ghostty_terminal_free(vt->terminal);
    delete vt;
}

extern "C" void mewla_vt_resize(MewlaVt* vt, uint16_t cols, uint16_t rows, double cellWidth, double cellHeight)
{
    if (cols == 0 || rows == 0) {
        return;
    }
    vt->cols = cols;
    vt->rows = rows;
    ghostty_terminal_resize(vt->terminal, cols, rows, roundPositivePixels(cellWidth), roundPositivePixels(cellHeight));
    vt->cell_width = cellWidth > 0 ? cellWidth : 1;
    vt->cell_height = cellHeight > 0 ? cellHeight : 1;
    vt->force_full = true;
}

// Runs `encode(buf, cap, &written)` into vt->encoded, growing it once if it was too small.
template <typename Encode>
static bool encodeInto(MewlaVt* vt, const uint8_t** out, size_t* outLength, Encode encode)
{
    *out = nullptr;
    *outLength = 0;
    vt->encoded.resize(64);
    size_t written = 0;
    GhosttyResult res = encode(reinterpret_cast<uint8_t*>(vt->encoded.data()), vt->encoded.size(), &written);
    if (res == GHOSTTY_OUT_OF_SPACE) {
        vt->encoded.resize(written);
        res = encode(reinterpret_cast<uint8_t*>(vt->encoded.data()), vt->encoded.size(), &written);
    }
    if (res != GHOSTTY_SUCCESS || written == 0) {
        return false;
    }
    vt->encoded.resize(written);
    *out = reinterpret_cast<const uint8_t*>(vt->encoded.data());
    *outLength = written;
    return true;
}

// Whether the key's text is a character other than the key itself (its unshifted codepoint, or that letter in
// capitals): one the keyboard composed, as Option does on a Mac or iPad. No text, or the key's own, is not.
static bool composedByOption(const uint8_t* text, size_t textLength, uint32_t unshifted)
{
    if (!text || textLength == 0) return false;
    uint32_t c = 0;
    size_t need = text[0] < 0x80 ? 1 : (text[0] >> 5) == 0x6 ? 2 : (text[0] >> 4) == 0xe ? 3 : (text[0] >> 3) == 0x1e ? 4 : 0;
    if (need == 0 || need != textLength) return true; // more than one character, or not UTF-8: not the key's own
    c = need == 1 ? text[0] : text[0] & (0x7f >> need);
    for (size_t i = 1; i < need; i++) c = (c << 6) | (text[i] & 0x3f);
    uint32_t upper = unshifted >= 'a' && unshifted <= 'z' ? unshifted - 'a' + 'A' : unshifted;
    return c != unshifted && c != upper;
}

extern "C" bool mewla_vt_key(MewlaVt* vt, int32_t key, uint16_t mods, int32_t action, const uint8_t* text, size_t textLength,
    uint32_t unshifted, const uint8_t** out, size_t* outLength)
{
    *out = nullptr;
    *outLength = 0;
    if ((!vt->key_encoder && ghostty_key_encoder_new(nullptr, &vt->key_encoder) != GHOSTTY_SUCCESS) ||
        (!vt->key_event && ghostty_key_event_new(nullptr, &vt->key_event) != GHOSTTY_SUCCESS)) {
        return false;
    }
    // The program's modes now: cursor and keypad keys, the Kitty keyboard flags, modifyOtherKeys.
    ghostty_key_encoder_set_from_terminal(vt->key_encoder, vt->terminal);
    // Alt is an escape prefix, as on Linux and Android, unless Option composed a character of its own on a Mac or
    // iPad keyboard (Option+l is "@" on a German layout): then that character is what the person typed. Built for
    // Apple platforms, libghostty reads Alt as Option and sent "b" for Alt+b; the call above resets this option.
    GhosttyOptionAsAlt optionAsAlt = composedByOption(text, textLength, unshifted) ? GHOSTTY_OPTION_AS_ALT_FALSE : GHOSTTY_OPTION_AS_ALT_TRUE;
    ghostty_key_encoder_set(vt->key_encoder, GHOSTTY_KEY_ENCODER_OPT_MACOS_OPTION_AS_ALT, &optionAsAlt);
    GhosttyKeyEvent event = vt->key_event;
    ghostty_key_event_set_action(event, GhosttyKeyAction(action));
    ghostty_key_event_set_key(event, GhosttyKey(key));
    ghostty_key_event_set_mods(event, mods);
    ghostty_key_event_set_consumed_mods(event, 0);
    ghostty_key_event_set_composing(event, false);
    ghostty_key_event_set_utf8(event, GhosttyString{text, text ? textLength : 0});
    ghostty_key_event_set_unshifted_codepoint(event, unshifted);
    return encodeInto(vt, out, outLength, [&](uint8_t* buf, size_t cap, size_t* written) {
        return ghostty_key_encoder_encode(vt->key_encoder, event, buf, cap, written);
    });
}

extern "C" bool mewla_vt_mouse_tracking(MewlaVt* vt)
{
    bool tracking = false;
    return ghostty_terminal_get(vt->terminal, GHOSTTY_TERMINAL_DATA_MOUSE_TRACKING, &tracking) == GHOSTTY_SUCCESS && tracking;
}

extern "C" bool mewla_vt_mouse(MewlaVt* vt, int32_t action, int32_t button, uint16_t mods, double x, double y,
    const uint8_t** out, size_t* outLength)
{
    *out = nullptr;
    *outLength = 0;
    if (!mewla_vt_mouse_tracking(vt) ||
        (!vt->mouse_encoder && ghostty_mouse_encoder_new(nullptr, &vt->mouse_encoder) != GHOSTTY_SUCCESS) ||
        (!vt->mouse_event && ghostty_mouse_event_new(nullptr, &vt->mouse_event) != GHOSTTY_SUCCESS)) {
        return false;
    }
    ghostty_mouse_encoder_set_from_terminal(vt->mouse_encoder, vt->terminal);
    GhosttyMouseEncoderSize size = GHOSTTY_INIT_SIZED(GhosttyMouseEncoderSize);
    size.cell_width = std::max<uint32_t>(1, uint32_t(std::lround(vt->cell_width)));
    size.cell_height = std::max<uint32_t>(1, uint32_t(std::lround(vt->cell_height)));
    size.screen_width = size.cell_width * vt->cols;
    size.screen_height = size.cell_height * vt->rows;
    ghostty_mouse_encoder_set(vt->mouse_encoder, GHOSTTY_MOUSE_ENCODER_OPT_SIZE, &size);
    if (action == GHOSTTY_MOUSE_ACTION_PRESS) vt->mouse_pressed = true;
    if (action == GHOSTTY_MOUSE_ACTION_RELEASE) vt->mouse_pressed = false;
    const bool pressed = vt->mouse_pressed;
    ghostty_mouse_encoder_set(vt->mouse_encoder, GHOSTTY_MOUSE_ENCODER_OPT_ANY_BUTTON_PRESSED, &pressed);
    GhosttyMouseEvent event = vt->mouse_event;
    ghostty_mouse_event_set_action(event, GhosttyMouseAction(action));
    if (button > 0) ghostty_mouse_event_set_button(event, GhosttyMouseButton(button));
    else ghostty_mouse_event_clear_button(event);
    ghostty_mouse_event_set_mods(event, mods);
    ghostty_mouse_event_set_position(event, GhosttyMousePosition{float(x), float(y)});
    return encodeInto(vt, out, outLength, [&](uint8_t* buf, size_t cap, size_t* written) {
        return ghostty_mouse_encoder_encode(vt->mouse_encoder, event, buf, cap, written);
    });
}

extern "C" bool mewla_vt_link(MewlaVt* vt, uint16_t col, uint16_t row, const uint8_t** out, size_t* outLength)
{
    *out = nullptr;
    *outLength = 0;
    GhosttyPoint point{};
    point.tag = GHOSTTY_POINT_TAG_VIEWPORT;
    point.value.coordinate.x = col;
    point.value.coordinate.y = row;
    GhosttyGridRef ref{};
    if (col >= vt->cols || row >= vt->rows || ghostty_terminal_grid_ref(vt->terminal, point, &ref) != GHOSTTY_SUCCESS) {
        return false;
    }
    return encodeInto(vt, out, outLength, [&](uint8_t* buf, size_t cap, size_t* written) {
        return ghostty_grid_ref_hyperlink_uri(&ref, buf, cap, written);
    });
}

extern "C" bool mewla_vt_synchronized(MewlaVt* vt)
{
    GhosttyTerminalModeConfig mode{GHOSTTY_MODE_SYNCHRONIZED_OUTPUT, false};
    return ghostty_terminal_get(vt->terminal, GHOSTTY_TERMINAL_DATA_MODE, &mode) == GHOSTTY_SUCCESS && mode.value;
}

extern "C" void mewla_vt_end_synchronized(MewlaVt* vt)
{
    GhosttyTerminalModeConfig mode{GHOSTTY_MODE_SYNCHRONIZED_OUTPUT, false};
    ghostty_terminal_set(vt->terminal, GHOSTTY_TERMINAL_OPT_MODE, &mode);
}

extern "C" bool mewla_vt_focus(MewlaVt* vt, bool focused, const uint8_t** out, size_t* outLength)
{
    *out = nullptr;
    *outLength = 0;
    GhosttyTerminalModeConfig mode{GHOSTTY_MODE_FOCUS_EVENT, false};
    if (ghostty_terminal_get(vt->terminal, GHOSTTY_TERMINAL_DATA_MODE, &mode) != GHOSTTY_SUCCESS || !mode.value) {
        return false;
    }
    return encodeInto(vt, out, outLength, [&](uint8_t* buf, size_t cap, size_t* written) {
        return ghostty_focus_encode(focused ? GHOSTTY_FOCUS_GAINED : GHOSTTY_FOCUS_LOST, buf, cap, written);
    });
}

extern "C" bool mewla_vt_set_theme(
    MewlaVt* vt, uint32_t foreground, uint32_t background, uint32_t cursor,
    const uint32_t* palette, size_t paletteCount)
{
    if (paletteCount < 256) {
        LOGE("setTheme palette too small: %zu", paletteCount);
        return false;
    }
    const GhosttyColorRgb fg = rgbOf(foreground);
    const GhosttyColorRgb bg = rgbOf(background);
    const GhosttyColorRgb cursorColor = rgbOf(cursor);
    std::array<GhosttyColorRgb, 256> colors = {};
    for (size_t i = 0; i < 256; i++) {
        colors[i] = rgbOf(palette[i]);
    }
    const struct { GhosttyTerminalOption option; const void* value; const char* label; } options[] = {
        { GHOSTTY_TERMINAL_OPT_COLOR_FOREGROUND, &fg, "foreground" },
        { GHOSTTY_TERMINAL_OPT_COLOR_BACKGROUND, &bg, "background" },
        { GHOSTTY_TERMINAL_OPT_COLOR_CURSOR, &cursorColor, "cursor" },
        { GHOSTTY_TERMINAL_OPT_COLOR_PALETTE, colors.data(), "palette" },
    };
    for (const auto& o : options) {
        const GhosttyResult res = ghostty_terminal_set(vt->terminal, o.option, o.value);
        if (res != GHOSTTY_SUCCESS) {
            LOGE("ghostty_terminal_set %s failed: %d", o.label, res);
            return false;
        }
    }
    vt->force_full = true;
    vt->legible.fill({});
    return true;
}

extern "C" void mewla_vt_write(MewlaVt* vt, const uint8_t* data, size_t length)
{
    if (!data || length == 0) {
        return;
    }
    ghostty_terminal_vt_write(vt->terminal, data, length);
}

// The color a faint run is drawn in: halfway to the background it sits on.
static uint32_t faded(uint32_t fg, uint32_t bg)
{
    auto mix = [](uint32_t a, uint32_t b, int shift) { return ((((a >> shift) & 0xff) + ((b >> shift) & 0xff)) / 2) << shift; };
    return 0xff000000u | mix(fg, bg, 16) | mix(fg, bg, 8) | mix(fg, bg, 0);
}

// Text on a light background reads at 4.5:1 at least (WCAG AA for body text). A program that picks its colors for a
// dark terminal (Claude Code's dark theme: its pick at 1.9:1 on white, its notes at 2.9:1) and faint text (half way to
// the background, 3.5:1 for ink on white) would otherwise fade into a light theme. Dark themes are drawn as they are.
static constexpr double kTextContrast = 4.5;
// Lines and dots that are not text (box drawing, braille graphs and logos): 3:1, WCAG's for graphics.
static constexpr double kGraphicContrast = 3.0;

// How far a glyph's color is held to the background: 0 for a fill whose color is its shape (blocks and shades, a
// Powerline cap, legacy-computing pixel art: a prompt's segment or a half-block picture keeps its exact colors),
// kGraphicContrast for lines and dots, kTextContrast for the rest.
static double contrastFor(uint32_t cp)
{
    if ((cp >= 0x2580 && cp <= 0x259F) || (cp >= 0xE0B0 && cp <= 0xE0D7) || (cp >= 0x1FB00 && cp <= 0x1FBFF)) return 0;
    if ((cp >= 0x2500 && cp <= 0x257F) || (cp >= 0x2800 && cp <= 0x28FF)) return kGraphicContrast;
    return kTextContrast;
}

static double linear(uint32_t channel)
{
    const double c = channel / 255.0;
    return c <= 0.04045 ? c / 12.92 : std::pow((c + 0.055) / 1.055, 2.4);
}

static double luminance(uint32_t rgb)
{
    return 0.2126 * linear((rgb >> 16) & 0xff) + 0.7152 * linear((rgb >> 8) & 0xff) + 0.0722 * linear(rgb & 0xff);
}

static double contrast(double a, double b)
{
    return (std::max(a, b) + 0.05) / (std::min(a, b) + 0.05);
}

// A background is light when black text on it reads better than white (its luminance above 0.179).
static bool isLight(uint32_t bg)
{
    return contrast(luminance(bg), 0) > contrast(luminance(bg), 1);
}

struct Oklab { double l, a, b; };

static Oklab oklabOf(uint32_t rgb)
{
    const double r = linear((rgb >> 16) & 0xff), g = linear((rgb >> 8) & 0xff), b = linear(rgb & 0xff);
    const double l = std::cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b);
    const double m = std::cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b);
    const double s = std::cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
    return { 0.2104542553 * l + 0.7936177850 * m - 0.0040720468 * s,
             1.9779984951 * l - 2.4285922050 * m + 0.4505937099 * s,
             0.0259040371 * l + 0.7827717662 * m - 0.8086757660 * s };
}

// Linear sRGB of an Oklab color; false when it is outside sRGB.
static bool linearOf(const Oklab& c, double out[3])
{
    const double l = std::pow(c.l + 0.3963377774 * c.a + 0.2158037573 * c.b, 3);
    const double m = std::pow(c.l - 0.1055613458 * c.a - 0.0638541728 * c.b, 3);
    const double s = std::pow(c.l - 0.0894841775 * c.a - 1.2914855480 * c.b, 3);
    out[0] = 4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s;
    out[1] = -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s;
    out[2] = -0.0041960863 * l - 0.7034186147 * m + 1.7076147010 * s;
    const double e = 1e-6;
    return out[0] >= -e && out[0] <= 1 + e && out[1] >= -e && out[1] <= 1 + e && out[2] >= -e && out[2] <= 1 + e;
}

static uint32_t channelOf(double linearValue)
{
    const double c = std::clamp(linearValue, 0.0, 1.0);
    const double v = c <= 0.0031308 ? c * 12.92 : 1.055 * std::pow(c, 1 / 2.4) - 0.055;
    return uint32_t(std::lround(std::clamp(v, 0.0, 1.0) * 255));
}

// The most chroma sRGB holds at Oklab lightness `l` in the direction (a, b) (unit length).
static double chromaLimit(double l, double a, double b)
{
    double rgb[3], lo = 0, hi = 0.5;
    for (int i = 0; i < 20; i++) {
        const double mid = (lo + hi) / 2;
        if (linearOf({ l, a * mid, b * mid }, rgb)) lo = mid; else hi = mid;
    }
    return lo;
}

// fg's hue at Oklab lightness `l`, as colorful there as fg is at its own: the same share of the chroma sRGB holds
// at each lightness (a pale blue darkened is a blue, not a grey-blue). A near-grey keeps its own small chroma (an
// off-white is not turned brown), with a blend between the two up to chroma 0.06.
static uint32_t atLightness(const Oklab& fg, double l)
{
    const double chroma = std::hypot(fg.a, fg.b);
    double rgb[3] = { 0, 0, 0 };
    if (chroma < 1e-4) {
        linearOf({ l, 0, 0 }, rgb);
    } else {
        const double a = fg.a / chroma, b = fg.b / chroma;
        const double own = chromaLimit(fg.l, a, b), there = chromaLimit(l, a, b);
        const double share = own > 0 ? std::min(1.0, chroma / own) : 0;
        const double w = std::clamp((chroma - 0.02) / 0.04, 0.0, 1.0);
        const double c = std::min(there, (1 - w) * chroma + w * share * there);
        linearOf({ l, a * c, b * c }, rgb);
    }
    return 0xff000000u | (channelOf(rgb[0]) << 16) | (channelOf(rgb[1]) << 8) | channelOf(rgb[2]);
}

// fg made legible on bg: unchanged at `target` or more, else moved in Oklab lightness (darker on a light
// background, lighter on a dark one) only as far as it takes, its hue and colorfulness kept, so a pick stays blue
// and an error red.
// Text a program gave its own background's color (both set, the same) is hidden on purpose and stays so.
static uint32_t legible(MewlaVt* vt, uint32_t fg, uint32_t bg, bool ownBg, double target)
{
    fg |= 0xff000000u;
    bg |= 0xff000000u;
    if (fg == bg && ownBg) return fg;
    // The target in the key's alpha byte (fg is opaque, so the answer for text and for lines never mix).
    const uint64_t key = (uint64_t((fg & 0xffffffu) | (target < kTextContrast ? 0xfe000000u : 0xff000000u)) << 32) | bg;
    MewlaVt::Legible& slot = vt->legible[(key * 0x9E3779B97F4A7C15ull) >> 56];
    if (slot.key == key) return slot.fg;
    const double bgLum = luminance(bg);
    uint32_t result = fg;
    if (contrast(luminance(fg), bgLum) < target) {
        const Oklab c = oklabOf(fg);
        const bool darker = contrast(bgLum, 0) >= contrast(bgLum, 1);
        double near = c.l, far = darker ? 0 : 1;
        result = darker ? 0xff000000u : 0xffffffffu;
        for (int i = 0; i < 20; i++) {
            const double mid = (near + far) / 2;
            const uint32_t candidate = atLightness(c, mid);
            if (contrast(luminance(candidate), bgLum) >= target) {
                far = mid;
                result = candidate;
            } else {
                near = mid;
            }
        }
    }
    slot = { key, result };
    return result;
}

extern "C" bool mewla_vt_frame(MewlaVt* vt, bool forceFull, MewlaVtFrame* out)
{
    *out = MewlaVtFrame{};
    if (ghostty_render_state_update(vt->render_state, vt->terminal) != GHOSTTY_SUCCESS) {
        return false;
    }
    uint16_t rows = vt->rows, cols = vt->cols;
    ghostty_render_state_get(vt->render_state, GHOSTTY_RENDER_STATE_DATA_ROWS, &rows);
    ghostty_render_state_get(vt->render_state, GHOSTTY_RENDER_STATE_DATA_COLS, &cols);
    GhosttyRenderStateDirty dirty = GHOSTTY_RENDER_STATE_DIRTY_FALSE;
    ghostty_render_state_get(vt->render_state, GHOSTTY_RENDER_STATE_DATA_DIRTY, &dirty);
    const bool full = forceFull || vt->force_full || dirty == GHOSTTY_RENDER_STATE_DIRTY_FULL;

    GhosttyRenderStateCursor cursor = GHOSTTY_INIT_SIZED(GhosttyRenderStateCursor);
    const bool cursorKnown = ghostty_render_state_get(vt->render_state, GHOSTTY_RENDER_STATE_DATA_CURSOR, &cursor) == GHOSTTY_SUCCESS;
    const bool cursorIn = cursorKnown && cursor.viewport_has_value;
    const int32_t cursorStyle = !cursorKnown ? 1
        : cursor.visual_style == GHOSTTY_CURSOR_STYLE_BAR ? 0
        : cursor.visual_style == GHOSTTY_CURSOR_STYLE_UNDERLINE ? 2
        : cursor.visual_style == GHOSTTY_CURSOR_STYLE_BLOCK_HOLLOW ? 3 : 1;

    std::vector<int32_t>& meta = vt->meta;
    std::u16string& text = vt->text;
    meta.clear();
    text.clear();
    meta.insert(meta.end(), {rows, cols, cursorIn ? cursor.viewport_x : 0, cursorIn ? cursor.viewport_y : 0,
        cursorIn && cursor.visible ? 1 : 0, full ? 1 : 0, 0, cursorStyle, cursorKnown && cursor.blinking ? 1 : 0,
        cursorIn && cursor.wide_tail ? 1 : 0});
    int32_t dirtyCount = 0;

    if (full || dirty != GHOSTTY_RENDER_STATE_DIRTY_FALSE) {
        GhosttyRenderStateColors colors = GHOSTTY_INIT_SIZED(GhosttyRenderStateColors);
        ghostty_render_state_get(vt->render_state, GHOSTTY_RENDER_STATE_DATA_COLORS, &colors);
        const uint32_t themeBg = argbOf(colors.background);
        const bool lightTheme = isLight(themeBg);
        GhosttyRenderStateRowIterator it = nullptr;
        GhosttyRenderStateRowCells cells = nullptr;
        if (ghostty_render_state_row_iterator_new(nullptr, &it) != GHOSTTY_SUCCESS || !it ||
            ghostty_render_state_row_cells_new(nullptr, &cells) != GHOSTTY_SUCCESS || !cells ||
            ghostty_render_state_get(vt->render_state, GHOSTTY_RENDER_STATE_DATA_ROW_ITERATOR, &it) != GHOSTTY_SUCCESS) {
            ghostty_render_state_row_cells_free(cells);
            ghostty_render_state_row_iterator_free(it);
            return false;
        }
        std::vector<uint32_t> grapheme;
        int32_t index = 0;
        while (ghostty_render_state_row_iterator_next(it)) {
            bool rowDirty = true;
            ghostty_render_state_row_get(it, GHOSTTY_RENDER_STATE_ROW_DATA_DIRTY, &rowDirty);
            if (!(full || rowDirty) || ghostty_render_state_row_get(it, GHOSTTY_RENDER_STATE_ROW_DATA_CELLS, &cells) != GHOSTTY_SUCCESS) {
                index++;
                continue;
            }
            GhosttyRow rawRow = 0;
            bool wrapped = false;
            if (ghostty_render_state_row_get(it, GHOSTTY_RENDER_STATE_ROW_DATA_RAW, &rawRow) == GHOSTTY_SUCCESS) {
                ghostty_row_get(rawRow, GHOSTTY_ROW_DATA_WRAP, &wrapped);
            }
            dirtyCount++;
            meta.push_back(index);
            const size_t runCountAt = meta.size();
            meta.push_back(0);
            meta.push_back(wrapped ? 1 : 0);
            int32_t col = 0, runs = 0;
            int32_t runCol = -1, runCells = 0, runFlags = 0;
            uint32_t runFg = 0, runBg = 0, runUl = 0;
            bool runSingle = false;
            size_t runStart = 0;
            auto flush = [&]() {
                if (runCol < 0) return;
                // Blank cells with nothing to draw (no background, no line through or under them) are left out.
                bool blank = runBg == 0 && (runFlags & ~(MEWLA_VT_BOLD | MEWLA_VT_ITALIC | MEWLA_VT_FAINT | MEWLA_VT_BLINK | MEWLA_VT_INVERSE)) == 0;
                for (size_t i = runStart; blank && i < text.size(); i++) blank = text[i] == u' ';
                if (blank) {
                    text.resize(runStart);
                } else {
                    meta.insert(meta.end(), {runCol, runCells, int32_t(runFg), int32_t(runBg), runFlags | (runSingle ? MEWLA_VT_CLUSTER : 0), int32_t(runUl),
                        int32_t(runStart), int32_t(text.size() - runStart)});
                    runs++;
                }
                runCol = -1;
                runCells = 0;
            };
            while (ghostty_render_state_row_cells_next(cells)) {
                GhosttyCell cell = 0;
                if (ghostty_render_state_row_cells_get(cells, GHOSTTY_RENDER_STATE_ROW_CELLS_DATA_RAW, &cell) != GHOSTTY_SUCCESS) {
                    col++;
                    continue;
                }
                GhosttyCellWide wide = GHOSTTY_CELL_WIDE_NARROW;
                ghostty_cell_get(cell, GHOSTTY_CELL_DATA_WIDE, &wide);
                if (wide == GHOSTTY_CELL_WIDE_SPACER_TAIL || wide == GHOSTTY_CELL_WIDE_SPACER_HEAD) {
                    col++;
                    continue;
                }
                GhosttyStyle style{};
                ghostty_style_default(&style);
                ghostty_render_state_row_cells_get(cells, GHOSTTY_RENDER_STATE_ROW_CELLS_DATA_STYLE, &style);
                GhosttyColorRgb fgc = colors.foreground;
                const bool hasFg = ghostty_render_state_row_cells_get(cells, GHOSTTY_RENDER_STATE_ROW_CELLS_DATA_FG_COLOR, &fgc) == GHOSTTY_SUCCESS;
                GhosttyColorRgb bgc = colors.background;
                const bool hasBg = ghostty_render_state_row_cells_get(cells, GHOSTTY_RENDER_STATE_ROW_CELLS_DATA_BG_COLOR, &bgc) == GHOSTTY_SUCCESS;
                uint32_t fg = argbOf(resolveEffectiveForeground(style, colors, hasFg, fgc));
                GhosttyColorRgb eb;
                uint32_t bg = resolveEffectiveBackground(style, colors, hasBg, bgc, &eb) ? argbOf(eb) : 0;
                const bool inverse = (style.flags & GHOSTTY_STYLE_FLAG_INVERSE) != 0;
                if (inverse) {
                    // The swap is done here: an inverse blank (a TUI's cursor or bar) keeps its block.
                    const uint32_t swapped = bg ? bg : themeBg;
                    bg = fg;
                    fg = swapped;
                }
                if (style.flags & GHOSTTY_STYLE_FLAG_FAINT) fg = faded(fg, bg ? bg : themeBg);
                // Concealed text (SGR 8, e.g. the daemon's origin marker) is packed as blanks: its
                // background stays, its glyphs and lines do not.
                const bool concealed = (style.flags & GHOSTTY_STYLE_FLAG_INVISIBLE) != 0;
                int32_t underline = concealed ? 0 : int32_t(GHOSTTY_STYLE_UNDERLINE(style));
                if (underline < 0 || underline > 5) underline = 1;
                uint32_t ul = 0;
                GhosttyColorRgb ulc;
                if (underline && resolveStyleColor(style.underline_color, colors, &ulc)) ul = argbOf(ulc);
                const int32_t flags = (style.flags & GHOSTTY_STYLE_FLAG_BOLD ? MEWLA_VT_BOLD : 0) |
                    (style.flags & GHOSTTY_STYLE_FLAG_ITALIC ? MEWLA_VT_ITALIC : 0) |
                    (style.flags & GHOSTTY_STYLE_FLAG_FAINT ? MEWLA_VT_FAINT : 0) |
                    (inverse ? MEWLA_VT_INVERSE : 0) |
                    ((style.flags & GHOSTTY_STYLE_FLAG_STRIKETHROUGH) && !concealed ? MEWLA_VT_STRIKE : 0) |
                    ((style.flags & GHOSTTY_STYLE_FLAG_OVERLINE) && !concealed ? MEWLA_VT_OVERLINE : 0) |
                    (style.flags & GHOSTTY_STYLE_FLAG_BLINK ? MEWLA_VT_BLINK : 0) |
                    (underline << MEWLA_VT_UNDERLINE_SHIFT);
                const int32_t width = wide == GHOSTTY_CELL_WIDE_WIDE ? 2 : 1;
                // The cell's text: one code point, or a grapheme of several.
                bool hasText = false;
                ghostty_cell_get(cell, GHOSTTY_CELL_DATA_HAS_TEXT, &hasText);
                uint32_t cp = 0;
                ghostty_cell_get(cell, GHOSTTY_CELL_DATA_CODEPOINT, &cp);
                uint32_t glen = 0;
                if (concealed || !hasText || cp == 0) {
                    cp = ' ';
                } else if (ghostty_render_state_row_cells_get(cells, GHOSTTY_RENDER_STATE_ROW_CELLS_DATA_GRAPHEMES_LEN, &glen) == GHOSTTY_SUCCESS && glen > 1) {
                    grapheme.assign(glen, 0);
                    GhosttyCodepointBuffer b{};
                    b.ptr = grapheme.data();
                    b.cap = grapheme.size();
                    if (ghostty_render_state_row_cells_get(cells, GHOSTTY_RENDER_STATE_ROW_CELLS_DATA_GRAPHEMES_BUF, &b) != GHOSTTY_SUCCESS) glen = 0;
                    else glen = uint32_t(b.len);
                }
                if (lightTheme && !concealed) {
                    const double target = contrastFor(cp);
                    if (target > 0) fg = legible(vt, fg, bg ? bg : themeBg, bg != 0, target);
                }
                // A cell that is not one UTF-16 unit wide and one cell wide stands alone, so a plain run
                // maps text unit i to cell col + i.
                const bool single = width == 2 || glen > 1 || cp > 0xFFFF;
                if (runCol < 0 || single || runSingle || fg != runFg || bg != runBg || flags != runFlags || ul != runUl) {
                    flush();
                    runCol = col;
                    runFg = fg;
                    runBg = bg;
                    runFlags = flags;
                    runUl = ul;
                    runSingle = single;
                    runStart = text.size();
                }
                if (glen > 1) {
                    for (size_t i = 0; i < glen; i++) appendUtf16(&text, grapheme[i]);
                } else {
                    appendUtf16(&text, cp);
                }
                // The wide cell's spacer tail comes next and counts its own column.
                runCells += width;
                col++;
            }
            flush();
            meta[runCountAt] = runs;
            markDrawingHints(meta, runCountAt + 2, runs, text, int32_t(vt->cols));
            index++;
        }
        ghostty_render_state_row_cells_free(cells);
        ghostty_render_state_row_iterator_free(it);
        clearRenderStateDirty(vt->render_state);
        vt->force_full = false;
    }
    meta[6] = dirtyCount;
    out->meta = meta.data();
    out->meta_count = meta.size();
    out->text = reinterpret_cast<const uint16_t*>(text.data());
    out->text_count = text.size();
    return true;
}
