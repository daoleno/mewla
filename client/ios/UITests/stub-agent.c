// A stand-in for Claude Code in the iOS UI test's daemon (client/scripts/ios-ui-rig.sh): it looks like an installed
// Claude to the daemon (its name, `--version`, a ready prompt) and keeps the Session's transcript where Claude keeps it
// ($HOME/.claude/projects/<cwd with every other character a dash>/<session id>.jsonl), which is what the daemon reads:
//   - for the first message the daemon types (a paste, then Enter), that message and, when $HOME/stub-reply.md exists,
//     that file as the reply (a card);
//   - for each later one, that message and the reply "Got it: <its first line>".
// Like Claude, it asks the terminal for bracketed paste, so a message of many lines arrives as one.
// No model, no network.
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <sys/time.h>
#include <termios.h>
#include <time.h>
#include <unistd.h>

static char transcript[8448];
static char session[128];
static char cwd[2048];
static char last_uuid[40];

static void uuid(char out[40]) {
  unsigned char b[16];
  FILE *r = fopen("/dev/urandom", "rb");
  if (!r || fread(b, 1, 16, r) != 16) {
    for (int i = 0; i < 16; i++) b[i] = (unsigned char)rand();
  }
  if (r) fclose(r);
  b[6] = (b[6] & 0x0f) | 0x40;
  b[8] = (b[8] & 0x3f) | 0x80;
  snprintf(out, 40, "%02x%02x%02x%02x-%02x%02x-%02x%02x-%02x%02x-%02x%02x%02x%02x%02x%02x", b[0], b[1], b[2], b[3], b[4],
           b[5], b[6], b[7], b[8], b[9], b[10], b[11], b[12], b[13], b[14], b[15]);
}

static void stamp(char out[64]) {
  struct timeval tv;
  gettimeofday(&tv, NULL);
  struct tm tm;
  gmtime_r(&tv.tv_sec, &tm);
  snprintf(out, 64, "%04d-%02d-%02dT%02d:%02d:%02d.%03dZ", tm.tm_year + 1900, tm.tm_mon + 1, tm.tm_mday, tm.tm_hour,
           tm.tm_min, tm.tm_sec, (int)(tv.tv_usec / 1000));
}

static void json_string(FILE *f, const char *s) {
  fputc('"', f);
  for (; *s; s++) {
    unsigned char c = (unsigned char)*s;
    if (c == '"' || c == '\\') fprintf(f, "\\%c", c);
    else if (c == '\n') fputs("\\n", f);
    else if (c == '\r') fputs("\\r", f);
    else if (c == '\t') fputs("\\t", f);
    else if (c < 0x20) fprintf(f, "\\u%04x", c);
    else fputc(c, f);
  }
  fputc('"', f);
}

// Appends one record: the person's message or the agent's reply.
static void record(int assistant, const char *text) {
  FILE *f = fopen(transcript, "a");
  if (!f) return;
  char id[40], at[64];
  uuid(id);
  stamp(at);
  fputs("{\"type\":", f);
  fputs(assistant ? "\"assistant\"" : "\"user\"", f);
  fprintf(f, ",\"uuid\":\"%s\",\"parentUuid\":", id);
  if (last_uuid[0]) fprintf(f, "\"%s\"", last_uuid);
  else fputs("null", f);
  fprintf(f, ",\"sessionId\":\"%s\",\"cwd\":", session);
  json_string(f, cwd);
  fprintf(f, ",\"timestamp\":\"%s\",\"message\":{", at);
  if (assistant) {
    fprintf(f, "\"id\":\"msg_%.8s\",\"role\":\"assistant\",\"model\":\"stub\",\"content\":[{\"type\":\"text\",\"text\":", id);
    json_string(f, text);
    fputs("}],\"stop_reason\":\"end_turn\"}}\n", f);
  } else {
    fputs("\"role\":\"user\",\"content\":", f);
    json_string(f, text);
    fputs("}}\n", f);
  }
  fclose(f);
  memcpy(last_uuid, id, sizeof(last_uuid));
}

static void prompt(void) {
  fputs("\033[H\033[2JClaude Code v2.1.0\n\n❯ \n  ⏵⏵ bypass permissions on (shift+tab to cycle)\n", stdout);
  fflush(stdout);
}

static char first_reply[8192];
static int answered;

static void reply_to(const char *message) {
  record(0, message);
  if (!answered++) {
    FILE *f = fopen(first_reply, "r");
    if (f) {
      static char body[65536];
      size_t len = fread(body, 1, sizeof(body) - 1, f);
      body[len] = 0;
      fclose(f);
      record(1, body);
      return;
    }
  }
  char reply[512];
  size_t n = strcspn(message, "\n");
  if (n > 200) n = 200;
  snprintf(reply, sizeof(reply), "Got it: %.*s", (int)n, message);
  record(1, reply);
}

int main(int argc, char **argv) {
  if (argc > 1 && (!strcmp(argv[1], "--version") || !strcmp(argv[1], "-v"))) {
    puts("2.1.0 (Claude Code)");
    return 0;
  }
  if (argc > 1 && !strcmp(argv[1], "auth")) {
    puts("{\"loggedIn\":true}");
    return 0;
  }
  for (int i = 1; i + 1 < argc; i++) {
    if (!strcmp(argv[i], "--session-id")) snprintf(session, sizeof(session), "%s", argv[i + 1]);
  }
  const char *home = getenv("HOME");
  if (!session[0] || !home || !getcwd(cwd, sizeof(cwd))) return 1;
  char dir[8192], project[2048];
  size_t k = 0;
  for (const char *c = cwd; *c && k + 1 < sizeof(project); c++) {
    project[k++] = ((*c >= 'a' && *c <= 'z') || (*c >= 'A' && *c <= 'Z') || (*c >= '0' && *c <= '9') || *c == '-') ? *c : '-';
  }
  project[k] = 0;
  snprintf(dir, sizeof(dir), "%s/.claude", home);
  mkdir(dir, 0700);
  snprintf(dir, sizeof(dir), "%s/.claude/projects", home);
  mkdir(dir, 0700);
  snprintf(dir, sizeof(dir), "%s/.claude/projects/%s", home, project);
  mkdir(dir, 0700);
  snprintf(transcript, sizeof(transcript), "%s/%s.jsonl", dir, session);

  snprintf(first_reply, sizeof(first_reply), "%s/stub-reply.md", home);

  struct termios tty;
  if (tcgetattr(STDIN_FILENO, &tty) == -1) return 1;
  struct termios raw = tty;
  raw.c_lflag &= ~(ECHO | ICANON);
  raw.c_iflag &= ~ICRNL;
  raw.c_cc[VMIN] = 1;
  raw.c_cc[VTIME] = 0;
  if (tcsetattr(STDIN_FILENO, TCSANOW, &raw) == -1) return 1;
  fputs("\033[?1049h\033[?2004h", stdout);
  prompt();
  // The typed message: bracketed paste markers dropped, Enter outside a paste submits it.
  static char message[65536];
  size_t used = 0;
  int pasting = 0;
  char esc[8];
  size_t escaped = 0;
  unsigned char c;
  while (read(STDIN_FILENO, &c, 1) == 1) {
    if (escaped || c == 0x1b) {
      esc[escaped++] = (char)c;
      if (escaped == 6 || (escaped > 1 && esc[1] != '[')) {
        if (escaped == 6 && !memcmp(esc, "\033[200~", 6)) pasting = 1;
        else if (escaped == 6 && !memcmp(esc, "\033[201~", 6)) pasting = 0;
        escaped = 0;
      }
      continue;
    }
    if ((c == '\r' || c == '\n') && !pasting) {
      while (used && (message[used - 1] == '\n' || message[used - 1] == ' ')) used--;
      message[used] = 0;
      if (used) reply_to(message);
      used = 0;
      prompt();
      continue;
    }
    if (c == 0x15) { used = 0; continue; }  // C-u
    if (c == 0x7f && used) { used--; continue; }
    if (used + 1 < sizeof(message)) message[used++] = (char)(c == '\r' ? '\n' : c);
  }
  fputs("\033[?2004l\033[?1049l", stdout);
  tcsetattr(STDIN_FILENO, TCSANOW, &tty);
  return 0;
}
