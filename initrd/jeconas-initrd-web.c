#define _GNU_SOURCE
#include <arpa/inet.h>
#include <ctype.h>
#include <dirent.h>
#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <linux/input.h>
#include <net/if.h>
#include <netinet/in.h>
#include <poll.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/file.h>
#include <sys/ioctl.h>
#include <sys/random.h>
#include <sys/select.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/time.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

#ifndef KEY_COPY
#define KEY_COPY 133
#endif

static char g_ver[32] = "1.16.3";
static char g_state[32] = "foreigndisks";
static char g_csrf[33] = {0};

static int64_t monotonic_ms(void) {
    struct timespec ts;
    if (clock_gettime(CLOCK_MONOTONIC, &ts) == 0) {
        return (int64_t)ts.tv_sec * 1000LL + (int64_t)(ts.tv_nsec / 1000000L);
    }
    return -1;
}

static int init_csrf_token(void) {
    unsigned char raw[16];
    size_t got = 0;
    while (got < sizeof(raw)) {
        ssize_t r = getrandom(raw + got, sizeof(raw) - got, 0);
        if (r < 0) {
            if (errno == EINTR) continue;
            break;
        }
        if (r == 0) break;
        got += (size_t)r;
    }
    if (got < sizeof(raw)) {
        int fd = open("/dev/urandom", O_RDONLY | O_CLOEXEC);
        if (fd >= 0) {
            while (got < sizeof(raw)) {
                ssize_t r = read(fd, raw + got, sizeof(raw) - got);
                if (r < 0) {
                    if (errno == EINTR) continue;
                    break;
                }
                if (r == 0) break;
                got += (size_t)r;
            }
            close(fd);
        }
    }
    if (got != sizeof(raw)) {
        /* Fail closed: empty g_csrf rejects all state-changing POST requests */
        g_csrf[0] = '\0';
        return -1;
    }
    for (size_t i = 0; i < sizeof(raw); i++) {
        snprintf(g_csrf + i * 2, 3, "%02x", raw[i]);
    }
    g_csrf[32] = '\0';
    return 0;
}

static int ct_eq(const char *a, const char *b) {
    if (!a || !b) return 0;
    size_t la = strlen(a), lb = strlen(b);
    if (la == 0 || la != lb) return 0;
    unsigned char diff = 0;
    for (size_t i = 0; i < la; i++) diff |= (unsigned char)(a[i] ^ b[i]);
    return diff == 0;
}

static int is_private_ipv4(uint32_t ip_be) {
    uint32_t ip = ntohl(ip_be);
    if ((ip >> 24) == 10) return 1;
    if ((ip >> 20) == (0xAC10 >> 4)) return 1; /* 172.16.0.0/12 */
    if ((ip >> 16) == 0xC0A8) return 1;        /* 192.168.0.0/16 */
    if ((ip >> 16) == 0xA9FE) return 1;        /* 169.254.0.0/16 */
    if ((ip >> 24) == 127) return 1;
    return 0;
}

static void get_lan_info(char *ip_out, size_t ip_sz, char *mac_out, size_t mac_sz) {
    snprintf(ip_out, ip_sz, "0.0.0.0");
    snprintf(mac_out, mac_sz, "00:00:00:00:00:00");
    const char *ifaces[] = {"eth0", "eth1", "bond0", "br0", NULL};
    int fd = socket(AF_INET, SOCK_DGRAM, 0);
    if (fd < 0) return;
    for (int i = 0; ifaces[i]; i++) {
        struct ifreq ifr;
        memset(&ifr, 0, sizeof(ifr));
        snprintf(ifr.ifr_name, IFNAMSIZ, "%s", ifaces[i]);
        if (ioctl(fd, SIOCGIFADDR, &ifr) == 0) {
            struct sockaddr_in *sa = (struct sockaddr_in *)&ifr.ifr_addr;
            if (sa->sin_addr.s_addr != 0) {
                inet_ntop(AF_INET, &sa->sin_addr, ip_out, (socklen_t)ip_sz);
                if (ioctl(fd, SIOCGIFHWADDR, &ifr) == 0) {
                    unsigned char *m = (unsigned char *)ifr.ifr_hwaddr.sa_data;
                    snprintf(mac_out, mac_sz, "%02x:%02x:%02x:%02x:%02x:%02x",
                             m[0], m[1], m[2], m[3], m[4], m[5]);
                }
                break;
            }
        }
    }
    close(fd);
}

static void read_trimmed(const char *path, char *buf, size_t sz, const char *defval) {
    FILE *f = fopen(path, "r");
    if (!f) {
        snprintf(buf, sz, "%s", defval);
        return;
    }
    if (!fgets(buf, (int)sz, f)) {
        snprintf(buf, sz, "%s", defval);
        fclose(f);
        return;
    }
    fclose(f);
    size_t len = strlen(buf);
    while (len > 0 && (buf[len - 1] == '\n' || buf[len - 1] == '\r' || buf[len - 1] == ' '))
        buf[--len] = '\0';
    if (len == 0) snprintf(buf, sz, "%s", defval);
}

static void html_escape_append(FILE *out, const char *s) {
    for (; *s; s++) {
        switch (*s) {
            case '&': fputs("&amp;", out); break;
            case '<': fputs("&lt;", out); break;
            case '>': fputs("&gt;", out); break;
            case '"': fputs("&quot;", out); break;
            case '\'': fputs("&#39;", out); break;
            default: fputc(*s, out); break;
        }
    }
}

static int valid_sd_name(const char *s) {
    return s && s[0] == 's' && s[1] == 'd' && s[2] >= 'a' && s[2] <= 'z' && s[3] == '\0';
}

static int is_removable_disk(const char *dn) {
    if (!valid_sd_name(dn)) return 1;
    char rp[64], val[16];
    snprintf(rp, sizeof(rp), "/sys/block/%.3s/removable", dn);
    read_trimmed(rp, val, sizeof(val), "1");
    return val[0] != '0';
}

static void append_disks_html(FILE *out, int *disk_count) {
    DIR *d = opendir("/sys/block");
    *disk_count = 0;
    if (!d) {
        fputs("<p>No se pudo leer /sys/block.</p>", out);
        return;
    }
    struct dirent *de;
    char devs[26][4];
    int n = 0;
    while ((de = readdir(d)) != NULL && n < 26) {
        if (valid_sd_name(de->d_name) && !is_removable_disk(de->d_name)) {
            memcpy(devs[n], de->d_name, 4);
            n++;
        }
    }
    closedir(d);

    /* Simple sort sda..sdz */
    for (int i = 0; i < n; i++) {
        for (int j = i + 1; j < n; j++) {
            if (strcmp(devs[i], devs[j]) > 0) {
                char tmp[4];
                memcpy(tmp, devs[i], 4);
                memcpy(devs[i], devs[j], 4);
                memcpy(devs[j], tmp, 4);
            }
        }
    }
    *disk_count = n;
    if (n == 0) {
        fputs("<div class='warn'>No se han detectado discos SATA en las bahías del NAS. Inserta al menos 1 disco y pulsa <b>Re-escanear discos</b>.</div>", out);
        return;
    }

    fputs("<table><thead><tr><th>Sel.</th><th>Disco</th><th>Modelo</th><th>Capacidad</th><th>Particiones / Estado actual</th></tr></thead><tbody>", out);
    for (int i = 0; i < n; i++) {
        char path[128], model[128], szbuf[64], parts[256];
        snprintf(path, sizeof(path), "/sys/block/%.3s/device/model", devs[i]);
        read_trimmed(path, model, sizeof(model), "Disco SATA");

        snprintf(path, sizeof(path), "/sys/block/%.3s/size", devs[i]);
        read_trimmed(path, szbuf, sizeof(szbuf), "0");
        unsigned long long sectors = strtoull(szbuf, NULL, 10);
        double gb = (double)sectors * 512.0 / 1000000000.0;

        parts[0] = '\0';
        int pcnt = 0;
        for (int p = 1; p <= 8; p++) {
            snprintf(path, sizeof(path), "/sys/block/%.3s/%.3s%d", devs[i], devs[i], p);
            struct stat st;
            if (stat(path, &st) == 0) {
                char one[32];
                snprintf(one, sizeof(one), "%s%.3s%d", pcnt ? ", " : "", devs[i], p);
                strncat(parts, one, sizeof(parts) - strlen(parts) - 1);
                pcnt++;
            }
        }
        if (!pcnt) snprintf(parts, sizeof(parts), "Sin particiones (virgen)");

        fprintf(out, "<tr><td><input type='checkbox' name='disk' value='%.3s' checked></td><td><code>/dev/%.3s</code></td><td>", devs[i], devs[i]);
        html_escape_append(out, model);
        fprintf(out, "</td><td>%.1f GB</td><td>", gb);
        html_escape_append(out, parts);
        fputs("</td></tr>", out);
    }
    fputs("</tbody></table>", out);
}

static void json_escape_copy(char *dst, size_t dst_sz, const char *src) {
    size_t j = 0;
    if (dst_sz == 0) return;
    for (size_t i = 0; src && src[i] && j + 1 < dst_sz; i++) {
        unsigned char c = (unsigned char)src[i];
        if (c == '"' || c == '\\') {
            if (j + 2 >= dst_sz) break;
            dst[j++] = '\\';
            dst[j++] = (char)c;
        } else if (c < 0x20) {
            continue;
        } else {
            dst[j++] = (char)c;
        }
    }
    dst[j] = '\0';
}

static int write_all(int fd, const void *buf, size_t len) {
    const unsigned char *p = (const unsigned char *)buf;
    size_t off = 0;
    while (off < len) {
        ssize_t w = write(fd, p + off, len - off);
        if (w < 0) {
            if (errno == EINTR) continue;
            return -1;
        }
        if (w == 0) return -1;
        off += (size_t)w;
    }
    return 0;
}

static ssize_t read_with_deadline(int fd, void *buf, size_t len, int64_t deadline_ms) {
    for (;;) {
        int64_t now = monotonic_ms();
        if (now < 0) return -2;
        int64_t rem = deadline_ms - now;
        if (rem <= 0) return -2;
        if (rem > INT_MAX) rem = INT_MAX;
        struct pollfd pfd;
        pfd.fd = fd;
        pfd.events = POLLIN;
        pfd.revents = 0;
        int pr = poll(&pfd, 1, (int)rem);
        if (pr == 0) return -2;
        if (pr < 0) {
            if (errno == EINTR) continue;
            return -1;
        }
        ssize_t n = read(fd, buf, len);
        if (n < 0 && errno == EINTR) continue;
        return n;
    }
}

static void send_http_resp(int cfd, const char *status, const char *ctype, const char *body, size_t blen) {
    char hdr[512];
    int hlen = snprintf(hdr, sizeof(hdr),
        "HTTP/1.1 %s\r\n"
        "Content-Type: %s\r\n"
        "Content-Length: %zu\r\n"
        "X-Content-Type-Options: nosniff\r\n"
        "X-Frame-Options: DENY\r\n"
        "Cache-Control: no-store\r\n"
        "Connection: close\r\n\r\n",
        status, ctype, blen);
    if (hlen <= 0 || (size_t)hlen >= sizeof(hdr)) return;
    if (write_all(cfd, hdr, (size_t)hlen) != 0) return;
    if (blen > 0) (void)write_all(cfd, body, blen);
}

static void send_redirect(int cfd, const char *loc) {
    char hdr[256];
    int hlen = snprintf(hdr, sizeof(hdr),
        "HTTP/1.1 303 See Other\r\nLocation: %s\r\nX-Content-Type-Options: nosniff\r\nX-Frame-Options: DENY\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
        loc);
    if (hlen > 0 && (size_t)hlen < sizeof(hdr)) (void)write_all(cfd, hdr, (size_t)hlen);
}

static const char *FAVICON_SVG =
    "<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 64 64'>"
    "<rect x='4' y='8' width='56' height='48' rx='8' fill='#0f172a' stroke='#0ea5e9' stroke-width='3'/>"
    "<rect x='11' y='16' width='8' height='30' rx='2' fill='#1e293b' stroke='#334155' stroke-width='1.5'/>"
    "<rect x='22' y='16' width='8' height='30' rx='2' fill='#1e293b' stroke='#334155' stroke-width='1.5'/>"
    "<rect x='33' y='16' width='8' height='30' rx='2' fill='#1e293b' stroke='#334155' stroke-width='1.5'/>"
    "<rect x='44' y='16' width='9' height='30' rx='2' fill='#1e293b' stroke='#334155' stroke-width='1.5'/>"
    "<rect x='13' y='19' width='4' height='3' rx='1' fill='#38bdf8'/>"
    "<rect x='24' y='19' width='4' height='3' rx='1' fill='#38bdf8'/>"
    "<rect x='35' y='19' width='4' height='3' rx='1' fill='#38bdf8'/>"
    "<rect x='46.5' y='19' width='4' height='3' rx='1' fill='#38bdf8'/>"
    "<circle cx='15' cy='50.5' r='2.2' fill='#22c55e'/><circle cx='24' cy='50.5' r='2' fill='#38bdf8'/></svg>";

static const char *CSS_HEAD =
    "<!DOCTYPE html><html lang='es'><head><meta charset='UTF-8'>"
    "<meta name='viewport' content='width=device-width,initial-scale=1'>"
    "<title>JecoNAS OS - Asistente de Instalación</title>"
    "<link rel='icon' type='image/svg+xml' href='/favicon.svg'>"
    "<style>body{background:#0b111b;color:#e2e8f0;font-family:system-ui,Segoe UI,sans-serif;margin:0;padding:24px}"
    ".box{max-width:760px;margin:0 auto;background:#111a28;border:1px solid #1e293b;border-radius:8px;padding:20px}"
    "h1{margin:0 0 6px;font-size:20px;color:#38bdf8}.sub{font-size:13px;color:#94a3b8;margin-bottom:16px}"
    ".warn{background:rgba(245,158,11,.12);border:1px solid #f59e0b;color:#fbbf24;padding:10px 12px;border-radius:6px;font-size:13px;margin:12px 0}"
    ".info{background:rgba(56,189,248,.1);border:1px solid #0ea5e9;color:#bae6fd;padding:10px 12px;border-radius:6px;font-size:13px;margin:12px 0}"
    ".danger{background:rgba(239,68,68,.12);border:1px solid #ef4444;color:#fca5a5;padding:10px 12px;border-radius:6px;font-size:13px;margin:12px 0}"
    "table{width:100%;border-collapse:collapse;margin:12px 0;font-size:13px}th,td{padding:8px;border-bottom:1px solid #1e293b;text-align:left}"
    "th{color:#94a3b8;font-weight:600}.row{display:flex;gap:10px;flex-wrap:wrap;align-items:center;margin-top:14px}"
    "button,a.btn{display:inline-block;padding:9px 14px;border-radius:6px;border:1px solid #334155;background:#1e293b;color:#e2e8f0;cursor:pointer;font-weight:600;text-decoration:none;font-size:13px}"
    ".prim{background:#0284c7;border-color:#0ea5e9;color:#fff}.red{background:#b91c1c;border-color:#ef4444;color:#fff}"
    "pre{background:#090d16;border:1px solid #1e293b;padding:12px;border-radius:6px;font-size:12px;min-height:160px;max-height:280px;overflow-y:auto;overflow-x:auto;white-space:pre-wrap;overscroll-behavior:contain;user-select:text;-webkit-user-select:text}"
    "</style></head><body><div class='box'>";

static int form_get_param(const char *body, const char *key, char *out, size_t out_sz) {
    out[0] = '\0';
    if (!body || !key) return 0;
    size_t klen = strlen(key);
    const char *p = body;
    while (*p) {
        const char *amp = strchr(p, '&');
        size_t tlen = amp ? (size_t)(amp - p) : strlen(p);
        if (tlen > klen && strncmp(p, key, klen) == 0 && p[klen] == '=') {
            size_t vlen = tlen - klen - 1;
            if (vlen >= out_sz) vlen = out_sz - 1;
            memcpy(out, p + klen + 1, vlen);
            out[vlen] = '\0';
            return 1;
        }
        if (!amp) break;
        p = amp + 1;
    }
    return 0;
}

static int64_t g_last_rescan_ms = -10000;

static void handle_http_client(int cfd) {
    struct timeval tv = {5, 0};
    setsockopt(cfd, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof(tv));
    setsockopt(cfd, SOL_SOCKET, SO_SNDTIMEO, &tv, sizeof(tv));

    int64_t deadline = monotonic_ms();
    if (deadline < 0) { close(cfd); return; }
    deadline += 5000;

    char req[8192];
    size_t total = 0;
    char *hdr_end = NULL;
    while (total < sizeof(req) - 1) {
        ssize_t n = read_with_deadline(cfd, req + total, sizeof(req) - 1 - total, deadline);
        if (n == -2) {
            send_http_resp(cfd, "408 Request Timeout", "text/plain", "Timeout", 7);
            close(cfd);
            return;
        }
        if (n < 0) {
            close(cfd);
            return;
        }
        if (n == 0) break;
        total += (size_t)n;
        req[total] = '\0';
        hdr_end = strstr(req, "\r\n\r\n");
        if (hdr_end) break;
    }
    if (total == 0 || !hdr_end) {
        if (total > 0) send_http_resp(cfd, "400 Bad Request", "text/plain", "Cabecera HTTP invalida", 22);
        close(cfd);
        return;
    }

    char method[16] = {0}, path[128] = {0};
    if (sscanf(req, "%15s %127s", method, path) != 2 || path[0] != '/') {
        send_http_resp(cfd, "400 Bad Request", "text/plain", "Peticion invalida", 17);
        close(cfd);
        return;
    }
    char *query = strchr(path, '?');
    if (query) *query++ = '\0';

    if (strcmp(method, "POST") == 0) {
        long cl = 0;
        int seen_cl = 0;
        for (const char *line = req; line < hdr_end; ) {
            const char *eol = strstr(line, "\r\n");
            if (!eol || eol > hdr_end) break;
            if (strncasecmp(line, "Transfer-Encoding:", 18) == 0) {
                send_http_resp(cfd, "501 Not Implemented", "text/plain", "Transfer-Encoding no soportado", 30);
                close(cfd);
                return;
            }
            if (strncasecmp(line, "Content-Length:", 15) == 0) {
                if (seen_cl) {
                    send_http_resp(cfd, "400 Bad Request", "text/plain", "Content-Length duplicado", 24);
                    close(cfd);
                    return;
                }
                seen_cl = 1;
                const char *p = line + 15;
                while (p < eol && (*p == ' ' || *p == '\t')) p++;
                if (p == eol || !isdigit((unsigned char)*p)) {
                    send_http_resp(cfd, "400 Bad Request", "text/plain", "Content-Length invalido", 23);
                    close(cfd);
                    return;
                }
                errno = 0;
                char *end = NULL;
                cl = strtol(p, &end, 10);
                while (end < eol && (*end == ' ' || *end == '\t')) end++;
                if (errno == ERANGE || end != eol || cl < 0) {
                    send_http_resp(cfd, "400 Bad Request", "text/plain", "Content-Length invalido", 23);
                    close(cfd);
                    return;
                }
                if (cl > 4096) {
                    send_http_resp(cfd, "413 Payload Too Large", "text/plain", "Payload demasiado grande", 24);
                    close(cfd);
                    return;
                }
            }
            line = eol + 2;
        }
        size_t hdr_len = (size_t)(hdr_end - req) + 4;
        if (hdr_len + (size_t)cl >= sizeof(req)) {
            send_http_resp(cfd, "413 Payload Too Large", "text/plain", "Payload demasiado grande", 24);
            close(cfd);
            return;
        }
        while (total < hdr_len + (size_t)cl) {
            ssize_t n = read_with_deadline(cfd, req + total, (hdr_len + (size_t)cl) - total, deadline);
            if (n == -2) {
                send_http_resp(cfd, "408 Request Timeout", "text/plain", "Timeout", 7);
                close(cfd);
                return;
            }
            if (n < 0) {
                close(cfd);
                return;
            }
            if (n == 0) break;
            total += (size_t)n;
        }
        if (total < hdr_len + (size_t)cl) {
            send_http_resp(cfd, "400 Bad Request", "text/plain", "Peticion incompleta", 19);
            close(cfd);
            return;
        }
        req[hdr_len + (size_t)cl] = '\0';
    }

    if (strcmp(method, "GET") == 0 && (strcmp(path, "/favicon.svg") == 0 || strcmp(path, "/favicon.ico") == 0)) {
        send_http_resp(cfd, "200 OK", "image/svg+xml", FAVICON_SVG, strlen(FAVICON_SVG));
        close(cfd);
        return;
    }

    if (strcmp(method, "GET") == 0 && strcmp(path, "/status") == 0) {
        char logbuf[16384];
        size_t out_len = 0;
        FILE *lf = fopen("/tmp/jn-inst.log", "r");
        if (!lf) {
            out_len = (size_t)snprintf(logbuf, sizeof(logbuf), "Esperando inicio...");
        } else {
            off_t fsz = 0;
            if (fseeko(lf, 0, SEEK_END) == 0 && (fsz = ftello(lf)) >= 0) {
                off_t start = (fsz > (off_t)(sizeof(logbuf) - 1)) ? fsz - (off_t)(sizeof(logbuf) - 1) : 0;
                (void)fseeko(lf, start, SEEK_SET);
            } else {
                rewind(lf);
            }
            out_len = fread(logbuf, 1, sizeof(logbuf) - 1, lf);
            logbuf[out_len] = '\0';
            fclose(lf);
        }
        send_http_resp(cfd, "200 OK", "text/plain; charset=utf-8", logbuf, out_len);
        close(cfd);
        return;
    }

    if (strcmp(method, "GET") == 0 && strcmp(path, "/installing") == 0) {
        char *buf = NULL;
        size_t sz = 0;
        FILE *mem = open_memstream(&buf, &sz);
        if (!mem) {
            send_http_resp(cfd, "500 Internal Server Error", "text/plain", "Sin memoria", 11);
            close(cfd);
            return;
        }
        fputs(CSS_HEAD, mem);
        fputs("<h1>JecoNAS OS ", mem);
        html_escape_append(mem, g_ver);
        fputs(" — Inicializando NAS</h1>"
              "<div class='sub'>Particionando discos, creando RAID-1 sistema (<code>/dev/md0</code>) y preparando instalación... El NAS se reiniciará automáticamente al terminar.</div>"
              "<pre id='log'>Cargando...</pre>"
              "<div id='phase-msg' class='info' style='display:none;'></div>"
              "<script>var lastTxt='',t=null,down=false;async function p(){var el=document.getElementById('log');try{var r=await fetch('/status',{cache:'no-store'});if(!r.ok)throw 0;var txt=await r.text();if(txt!==lastTxt){var atB=(el.scrollHeight-el.scrollTop-el.clientHeight)<36;el.textContent=txt;lastTxt=txt;if(atB)el.scrollTop=el.scrollHeight;}if(down){document.getElementById('phase-msg').style.display='none';down=false;}}catch(e){down=true;var m=document.getElementById('phase-msg');m.style.display='block';m.innerHTML='<b>Reiniciando e instalando JecoNAS OS en /dev/md0...</b> El registro anterior queda congelado para que puedas leerlo sin saltos. Espera ~2-3 min o abre el panel cuando termine: <a class=\"btn prim\" style=\"margin-left:8px;\" href=\"https://'+location.hostname+'\">Abrir Panel Web</a>';}}p();t=setInterval(p,1500);</script>"
              "</div></body></html>", mem);
        if (fclose(mem) == 0 && buf) {
            send_http_resp(cfd, "200 OK", "text/html; charset=utf-8", buf, sz);
        } else {
            send_http_resp(cfd, "500 Internal Server Error", "text/plain", "Sin memoria", 11);
        }
        free(buf);
        close(cfd);
        return;
    }

    if (strcmp(method, "POST") == 0 && strcmp(path, "/rescan") == 0) {
        char *body = hdr_end + 4;
        char csrf_val[64];
        if (!form_get_param(body, "csrf", csrf_val, sizeof(csrf_val)) || !ct_eq(csrf_val, g_csrf)) {
            send_redirect(cfd, "/?err=csrf");
            close(cfd);
            return;
        }
        int64_t now = monotonic_ms();
        if (now >= 0 && now - g_last_rescan_ms < 5000) {
            send_redirect(cfd, "/");
            close(cfd);
            return;
        }
        if (now >= 0) g_last_rescan_ms = now;
        DIR *sd = opendir("/sys/class/scsi_host");
        if (sd) {
            struct dirent *de;
            while ((de = readdir(sd)) != NULL) {
                if (de->d_name[0] == '.') continue;
                char sp[320];
                int sn = snprintf(sp, sizeof(sp), "/sys/class/scsi_host/%s/scan", de->d_name);
                if (sn <= 0 || (size_t)sn >= sizeof(sp)) continue;
                int sfd = open(sp, O_WRONLY | O_CLOEXEC);
                if (sfd >= 0) { (void)write_all(sfd, "- - -\n", 6); close(sfd); }
            }
            closedir(sd);
        }
        sleep(1);
        send_redirect(cfd, "/");
        close(cfd);
        return;
    }

    if (strcmp(method, "POST") == 0 && strcmp(path, "/install") == 0) {
        if (strcmp(g_state, "fwerror") == 0) {
            send_http_resp(cfd, "403 Forbidden", "text/plain; charset=utf-8",
                           "Inicializacion de discos deshabilitada en modo rescate de firmware", 66);
            close(cfd);
            return;
        }
        char *body = hdr_end + 4;
        char csrf_val[64], conf_val[16];
        if (!form_get_param(body, "csrf", csrf_val, sizeof(csrf_val)) || !ct_eq(csrf_val, g_csrf)) {
            send_redirect(cfd, "/?err=csrf");
            close(cfd);
            return;
        }
        /* Parse simple form: csrf=... & confirm=yes & disk=sda & disk=sdb ... */
        int confirmed = form_get_param(body, "confirm", conf_val, sizeof(conf_val)) && strcmp(conf_val, "yes") == 0;
        char *args[30];
        char disk_buf[28][4];
        int argc = 0, nbuf = 0;
        args[argc++] = "/sbin/jeconas-disk-init";

        char copy[4097];
        snprintf(copy, sizeof(copy), "%s", body);
        char *saveptr = NULL;
        for (char *tok = strtok_r(copy, "&", &saveptr); tok && argc < 28 && nbuf < 28; tok = strtok_r(NULL, "&", &saveptr)) {
            if (strncmp(tok, "disk=", 5) == 0) {
                const char *dn = tok + 5;
                if (valid_sd_name(dn) && !is_removable_disk(dn)) {
                    int dup = 0;
                    for (int k = 0; k < nbuf; k++) {
                        if (strcmp(disk_buf[k], dn) == 0) { dup = 1; break; }
                    }
                    if (dup) continue;
                    char sp[64];
                    snprintf(sp, sizeof(sp), "/sys/block/%.3s", dn);
                    struct stat st;
                    if (stat(sp, &st) == 0) {
                        memcpy(disk_buf[nbuf], dn, 4);
                        args[argc++] = disk_buf[nbuf++];
                    }
                }
            }
        }
        args[argc] = NULL;

        if (!confirmed || argc < 2) {
            send_redirect(cfd, "/?err=confirm");
            close(cfd);
            return;
        }
        int lk = open("/tmp/.jn_installing", O_CREAT | O_RDWR, 0600);
        if (lk < 0) {
            send_http_resp(cfd, "500 Internal Server Error", "text/plain", "Fallo al crear lock de instalacion", 34);
            close(cfd);
            return;
        }
        if (flock(lk, LOCK_EX | LOCK_NB) < 0) {
            int fe = errno;
            close(lk);
            if (fe == EWOULDBLOCK || fe == EAGAIN) {
                send_redirect(cfd, "/installing");
            } else {
                send_http_resp(cfd, "500 Internal Server Error", "text/plain", "Fallo bloqueando instalacion", 28);
            }
            close(cfd);
            return;
        }
        pid_t pid = fork();
        if (pid < 0) {
            close(lk);
            send_http_resp(cfd, "500 Internal Server Error", "text/plain", "Fallo al iniciar instalacion", 28);
            close(cfd);
            return;
        }
        if (pid == 0) {
            close(cfd);
            signal(SIGCHLD, SIG_DFL);
            signal(SIGPIPE, SIG_DFL);
            /* Keep lk open (inherited without O_CLOEXEC) so kernel releases flock on exit/SIGKILL */
            int nfd = open("/dev/null", O_RDONLY);
            if (nfd >= 0) { dup2(nfd, STDIN_FILENO); if (nfd > 2) close(nfd); }
            int lfd = open("/tmp/jn-inst.log", O_CREAT | O_WRONLY | O_TRUNC | O_CLOEXEC, 0644);
            if (lfd >= 0) { dup2(lfd, STDOUT_FILENO); dup2(lfd, STDERR_FILENO); if (lfd > 2) close(lfd); }
            long maxfd = sysconf(_SC_OPEN_MAX);
            if (maxfd < 64 || maxfd > 1024) maxfd = 1024;
            for (int f = 3; f < (int)maxfd; f++) {
                if (f != lk) close(f);
            }
            execv("/sbin/jeconas-disk-init", args);
            perror("execv jeconas-disk-init");
            _exit(127);
        }
        close(lk);
        send_redirect(cfd, "/installing");
        close(cfd);
        return;
    }

    if (strcmp(method, "GET") != 0 || strcmp(path, "/") != 0) {
        if (strcmp(path, "/") == 0) {
            send_http_resp(cfd, "405 Method Not Allowed", "text/plain", "Metodo no permitido", 19);
        } else {
            send_http_resp(cfd, "404 Not Found", "text/plain", "No encontrado", 13);
        }
        close(cfd);
        return;
    }

    /* GET / */
    char *buf = NULL;
    size_t sz = 0;
    FILE *mem = open_memstream(&buf, &sz);
    if (!mem) {
        send_http_resp(cfd, "500 Internal Server Error", "text/plain", "Sin memoria", 11);
        close(cfd);
        return;
    }
    int dcnt = 0;
    char ip[64], mac[32];
    get_lan_info(ip, sizeof(ip), mac, sizeof(mac));
    fputs(CSS_HEAD, mem);
    if (strcmp(g_state, "fwerror") == 0) {
        fputs("<h1>ReadyNAS RN104 — Modo Rescate JecoNAS OS ", mem);
        html_escape_append(mem, g_ver);
        fputs("</h1>", mem);
        fprintf(mem, "<div class='sub'>IP: <code>%s</code> · MAC: <code>%s</code> · Consola de rescate Telnet activa en puerto <code>23</code></div>", ip, mac);
        fputs("<div class='danger'>El NAS arrancó en modo rescate por un error de firmware o memoria NAND. Tus discos y particiones de datos <b>NO</b> han sido modificados. Usa un pendrive USB Recovery de JecoNAS (mantén pulsado <b>Backup</b> al encender) o la consola Telnet en el puerto <code>23</code>.</div>", mem);
        fputs("<h2 style='font-size:15px;margin:14px 0 6px;color:#94a3b8'>Registro de arranque (initrd)</h2><pre>", mem);
        FILE *lf = fopen("/tmp/jeconas-initrd.log", "r");
        if (!lf) {
            fputs("Sin registro disponible.", mem);
        } else {
            char logbuf[8192];
            off_t fsz = 0;
            if (fseeko(lf, 0, SEEK_END) == 0 && (fsz = ftello(lf)) >= 0) {
                off_t start = (fsz > (off_t)(sizeof(logbuf) - 1)) ? fsz - (off_t)(sizeof(logbuf) - 1) : 0;
                (void)fseeko(lf, start, SEEK_SET);
            } else {
                rewind(lf);
            }
            size_t r = fread(logbuf, 1, sizeof(logbuf) - 1, lf);
            logbuf[r] = '\0';
            fclose(lf);
            html_escape_append(mem, logbuf);
        }
        fputs("</pre></div></body></html>", mem);
    } else {
        fputs("<h1>ReadyNAS RN104 — Asistente de Instalación JecoNAS OS ", mem);
        html_escape_append(mem, g_ver);
        fputs("</h1>", mem);
        fprintf(mem, "<div class='sub'>IP: <code>%s</code> · MAC: <code>%s</code> · Consola de rescate Telnet activa en puerto <code>23</code></div>", ip, mac);
        if (query && strstr(query, "err=confirm")) {
            fputs("<div class='danger'>Debes seleccionar al menos 1 disco SATA fijo y marcar la casilla de confirmación de borrado.</div>", mem);
        } else if (query && strstr(query, "err=csrf")) {
            fputs("<div class='danger'>Token de seguridad inválido o caducado. Recarga la página e inténtalo de nuevo.</div>", mem);
        }
        fputs("<div class='warn'>No se encontró ninguna partición de sistema JecoNAS (<code>/dev/md0</code>) en las bahías actuales. Si tus discos tienen datos que deseas conservar, apaga el NAS y vuelve a insertarlos; no se ha modificado ningún disco.</div>", mem);
        fputs("<form method='POST' action='/install'>", mem);
        fprintf(mem, "<input type='hidden' name='csrf' value='%s'>", g_csrf);
        append_disks_html(mem, &dcnt);
        if (dcnt > 0) {
            fputs("<div class='danger'><label><input type='checkbox' name='confirm' value='yes' required> "
                  "<b>Entiendo que se borrarán todos los datos</b> de los discos seleccionados arriba para crear <code>/dev/md0</code> (4 GB sistema), <code>/dev/md1</code> (swap) y la partición libre para datos.</label></div><div class='info'>Tras reiniciar, entrarás al Panel Web donde podrás elegir <b>RAID 1 / RAID 5 / RAID 6 / RAID 10 / JBOD / Single</b> y crear tu volumen de datos.</div>", mem);
        }
        fputs("<div class='row'>", mem);
        if (dcnt > 0) {
            fputs("<button type='submit' class='red'>Inicializar discos e instalar JecoNAS OS</button>", mem);
        }
        fputs("<button type='submit' formaction='/rescan' formnovalidate class='prim'>Re-escanear discos (hot-plug)</button>", mem);
        fputs("</div></form></div></body></html>", mem);
    }
    if (fclose(mem) == 0 && buf) {
        send_http_resp(cfd, "200 OK", "text/html; charset=utf-8", buf, sz);
    } else {
        send_http_resp(cfd, "500 Internal Server Error", "text/plain", "Sin memoria", 11);
    }
    free(buf);
    close(cfd);
}

static void lcd_write_2lines(const char *l1, const char *l2) {
    char buf[128];
    int fd = open("/dev/lcd", O_WRONLY | O_CLOEXEC);
    if (fd >= 0) {
        int n = snprintf(buf, sizeof(buf), "\033[L+\014%-16.16s\n%-16.16s", l1, l2);
        if (n > 0 && (size_t)n < sizeof(buf)) (void)write_all(fd, buf, (size_t)n);
        close(fd);
    } else if ((fd = open("/proc/LCD", O_WRONLY | O_CLOEXEC)) >= 0) {
        int n = snprintf(buf, sizeof(buf), "1 \"%-16.16s\"\n2 \"%-16.16s\"\n", l1, l2);
        if (n > 0 && (size_t)n < sizeof(buf)) (void)write_all(fd, buf, (size_t)n);
        close(fd);
    }
}

static int run_boot_menu(void) {
    static const char *labels[7] = {
        "1: Normal",
        "2: Rescate Web",
        "3: Vol Read-Only",
        "4: OS Reinstall",
        "5: Factory Reset",
        "6: USB Recovery",
        "7: Reset Admin",
    };
    static const int codes[7] = {0, 10, 11, 12, 13, 14, 15};

    struct pollfd pfds[8];
    int nfds = 0;
    for (int i = 0; i < 8 && nfds < 8; i++) {
        char sysn[96], devp[64], nm[64];
        snprintf(sysn, sizeof(sysn), "/sys/class/input/event%d/device/name", i);
        FILE *fp = fopen(sysn, "r");
        if (!fp) continue;
        nm[0] = '\0';
        (void)!fgets(nm, sizeof(nm), fp);
        fclose(fp);
        if (!strcasestr(nm, "gpio")) continue;
        snprintf(devp, sizeof(devp), "/dev/input/event%d", i);
        int fd = open(devp, O_RDONLY | O_NONBLOCK | O_CLOEXEC);
        if (fd >= 0) {
            pfds[nfds].fd = fd;
            pfds[nfds].events = POLLIN;
            nfds++;
        }
    }
    if (nfds == 0) return 0;

    lcd_write_2lines("JecoNAS Boot", "Pulsa Backup...");

    int triggered = 0;
    for (int i = 0; i < nfds; i++) {
        unsigned char keybits[(KEY_MAX + 7) / 8];
        memset(keybits, 0, sizeof(keybits));
        if (ioctl(pfds[i].fd, EVIOCGKEY(sizeof(keybits)), keybits) >= 0) {
            if (keybits[KEY_COPY / 8] & (unsigned char)(1u << (KEY_COPY % 8))) {
                triggered = 1;
                break;
            }
        }
    }

    if (!triggered) {
        int64_t now = monotonic_ms();
        int64_t deadline = (now >= 0) ? now + 2500 : -1;
        while (!triggered && deadline >= 0) {
            int64_t cur = monotonic_ms();
            if (cur < 0) break;
            int64_t rem = deadline - cur;
            if (rem <= 0) break;
            if (rem > INT_MAX) rem = INT_MAX;
            int pr = poll(pfds, (nfds_t)nfds, (int)rem);
            if (pr == 0) break;
            if (pr < 0) {
                if (errno == EINTR) continue;
                break;
            }
            for (int i = 0; i < nfds; i++) {
                if (pfds[i].fd < 0) continue;
                if (pfds[i].revents & (POLLERR | POLLHUP | POLLNVAL)) { close(pfds[i].fd); pfds[i].fd = -1; continue; }
                if (!(pfds[i].revents & POLLIN)) continue;
                struct input_event ev;
                while (read(pfds[i].fd, &ev, sizeof(ev)) == (ssize_t)sizeof(ev)) {
                    if (ev.type == EV_KEY && ev.code == KEY_COPY && ev.value == 1) triggered = 1;
                }
            }
        }
    }
    if (!triggered) {
        lcd_write_2lines("JecoNAS OS", "Arrancando...");
        for (int i = 0; i < nfds; i++) if (pfds[i].fd >= 0) close(pfds[i].fd);
        return 0;
    }
    for (int i = 0; i < nfds; i++) {
        if (pfds[i].fd < 0) continue;
        struct input_event ev;
        while (read(pfds[i].fd, &ev, sizeof(ev)) == (ssize_t)sizeof(ev)) {}
    }

    int idx = 0;
    lcd_write_2lines("JecoNAS BootMenu", labels[idx]);
    int64_t step_now = monotonic_ms();
    int64_t step_deadline = (step_now >= 0) ? step_now + 3500 : -1;
    while (step_deadline >= 0) {
        int64_t cur = monotonic_ms();
        if (cur < 0) break;
        int64_t rem = step_deadline - cur;
        if (rem <= 0) break;
        if (rem > INT_MAX) rem = INT_MAX;
        int r = poll(pfds, (nfds_t)nfds, (int)rem);
        if (r == 0) break;
        if (r < 0) {
            if (errno == EINTR) continue;
            break;
        }
        int step = 0;
        for (int i = 0; i < nfds; i++) {
            if (pfds[i].fd < 0) continue;
            if (pfds[i].revents & (POLLERR | POLLHUP | POLLNVAL)) { close(pfds[i].fd); pfds[i].fd = -1; continue; }
            if (!(pfds[i].revents & POLLIN)) continue;
            struct input_event ev;
            while (read(pfds[i].fd, &ev, sizeof(ev)) == (ssize_t)sizeof(ev)) {
                if (ev.type == EV_KEY && ev.code == KEY_COPY && ev.value == 1) step = 1;
            }
        }
        if (step) {
            idx = (idx + 1) % 7;
            lcd_write_2lines("JecoNAS BootMenu", labels[idx]);
            int64_t sn = monotonic_ms();
            step_deadline = (sn >= 0) ? sn + 3500 : -1;
        }
    }

    if (idx == 4 || idx == 6) {
        lcd_write_2lines(idx == 6 ? "Reset AdminPass?" : "Confirmar Reset?", "Pulsa Backup=SI");
        for (int i = 0; i < nfds; i++) {
            if (pfds[i].fd < 0) continue;
            struct input_event ev;
            while (read(pfds[i].fd, &ev, sizeof(ev)) == (ssize_t)sizeof(ev)) {}
        }
        int conf = 0;
        int64_t cn = monotonic_ms();
        int64_t conf_deadline = (cn >= 0) ? cn + 5000 : -1;
        while (!conf && conf_deadline >= 0) {
            int64_t cur = monotonic_ms();
            if (cur < 0) break;
            int64_t rem = conf_deadline - cur;
            if (rem <= 0) break;
            if (rem > INT_MAX) rem = INT_MAX;
            int r = poll(pfds, (nfds_t)nfds, (int)rem);
            if (r == 0) break;
            if (r < 0) {
                if (errno == EINTR) continue;
                break;
            }
            for (int i = 0; i < nfds; i++) {
                if (pfds[i].fd < 0) continue;
                if (pfds[i].revents & (POLLERR | POLLHUP | POLLNVAL)) { close(pfds[i].fd); pfds[i].fd = -1; continue; }
                if (!(pfds[i].revents & POLLIN)) continue;
                struct input_event ev;
                while (read(pfds[i].fd, &ev, sizeof(ev)) == (ssize_t)sizeof(ev)) {
                    if (ev.type == EV_KEY && ev.code == KEY_COPY && ev.value == 1) conf = 1;
                }
            }
        }
        if (!conf) idx = 0;
    }

    for (int i = 0; i < nfds; i++) if (pfds[i].fd >= 0) close(pfds[i].fd);
    return codes[idx];
}

int main(int argc, char **argv) {
    signal(SIGCHLD, SIG_IGN);
    signal(SIGPIPE, SIG_IGN);
    for (int i = 1; i < argc; i++) {
        if (strcmp(argv[i], "--boot-menu") == 0) return run_boot_menu();
        if (strcmp(argv[i], "--version") == 0 && i + 1 < argc) snprintf(g_ver, sizeof(g_ver), "%s", argv[++i]);
        else if (strcmp(argv[i], "--state") == 0 && i + 1 < argc) snprintf(g_state, sizeof(g_state), "%s", argv[++i]);
    }

    init_csrf_token();

    int yes = 1;
    int ufd = socket(AF_INET, SOCK_DGRAM | SOCK_CLOEXEC, 0);
    if (ufd >= 0) {
        setsockopt(ufd, SOL_SOCKET, SO_REUSEADDR, &yes, sizeof(yes));
        struct sockaddr_in uaddr;
        memset(&uaddr, 0, sizeof(uaddr));
        uaddr.sin_family = AF_INET;
        uaddr.sin_addr.s_addr = INADDR_ANY;
        uaddr.sin_port = htons(57750);
        if (bind(ufd, (struct sockaddr *)&uaddr, sizeof(uaddr)) < 0) { close(ufd); ufd = -1; }
    }

    int hfd = socket(AF_INET, SOCK_STREAM | SOCK_CLOEXEC, 0);
    if (hfd >= 0) {
        setsockopt(hfd, SOL_SOCKET, SO_REUSEADDR, &yes, sizeof(yes));
        struct sockaddr_in haddr;
        memset(&haddr, 0, sizeof(haddr));
        haddr.sin_family = AF_INET;
        haddr.sin_addr.s_addr = INADDR_ANY;
        haddr.sin_port = htons(80);
        if (bind(hfd, (struct sockaddr *)&haddr, sizeof(haddr)) < 0 || listen(hfd, 8) < 0) {
            close(hfd);
            hfd = -1;
        }
    }

    if (ufd < 0 && hfd < 0) return 1;

    for (;;) {
        fd_set rfds;
        FD_ZERO(&rfds);
        int maxfd = -1;
        if (ufd >= 0) { FD_SET(ufd, &rfds); if (ufd > maxfd) maxfd = ufd; }
        if (hfd >= 0) { FD_SET(hfd, &rfds); if (hfd > maxfd) maxfd = hfd; }
        if (select(maxfd + 1, &rfds, NULL, NULL, NULL) < 0) {
            if (errno == EINTR) continue;
            break;
        }
        if (ufd >= 0 && FD_ISSET(ufd, &rfds)) {
            char buf[256];
            struct sockaddr_in src;
            socklen_t slen = sizeof(src);
            ssize_t r = recvfrom(ufd, buf, sizeof(buf) - 1, 0, (struct sockaddr *)&src, &slen);
            if (r > 0 && is_private_ipv4(src.sin_addr.s_addr)) {
                buf[r] = '\0';
                if (strncmp(buf, "JECONAS_DISCOVER", 16) == 0) {
                    char ip[64], mac[32], ver_esc[72], resp[512];
                    get_lan_info(ip, sizeof(ip), mac, sizeof(mac));
                    json_escape_copy(ver_esc, sizeof(ver_esc), g_ver);
                    int n = snprintf(resp, sizeof(resp),
                        "{\"product\":\"JecoNAS\",\"version\":\"%s\",\"fullVersion\":\"%s+armhf\","
                        "\"hostname\":\"jeconas\",\"model\":\"ReadyNAS RN104 (Instalador)\","
                        "\"platform\":\"rn104\",\"arch\":\"armhf\",\"ip\":\"%s\",\"mac\":\"%s\","
                        "\"httpPort\":80,\"httpsPort\":0,\"mode\":\"installer\",\"status\":\"%s\"}",
                        ver_esc, ver_esc, ip, mac,
                        strcmp(g_state, "fwerror") == 0 ? "Modo rescate (error firmware/NAND)" :
                        (strcmp(g_state, "nodisks") == 0 ? "Sin discos SATA" : "Disco sin SO (Instalador)"));
                    if (n > 0 && (size_t)n < sizeof(resp)) sendto(ufd, resp, (size_t)n, 0, (struct sockaddr *)&src, slen);
                }
            }
        }
        if (hfd >= 0 && FD_ISSET(hfd, &rfds)) {
            struct sockaddr_in caddr;
            socklen_t clen = sizeof(caddr);
            int cfd = accept4(hfd, (struct sockaddr *)&caddr, &clen, SOCK_CLOEXEC);
            if (cfd >= 0) {
                if (is_private_ipv4(caddr.sin_addr.s_addr)) {
                    handle_http_client(cfd);
                } else {
                    close(cfd);
                }
            }
        }
    }
    return 0;
}
