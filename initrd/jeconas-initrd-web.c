#define _GNU_SOURCE
#include <arpa/inet.h>
#include <dirent.h>
#include <errno.h>
#include <fcntl.h>
#include <linux/input.h>
#include <net/if.h>
#include <netinet/in.h>
#include <poll.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/select.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/wait.h>
#include <unistd.h>

static char g_ver[32] = "1.9.1";
static char g_state[32] = "foreigndisks";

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

static void append_disks_html(FILE *out, int *disk_count) {
    DIR *d = opendir("/sys/block");
    *disk_count = 0;
    if (!d) {
        fputs("<p>No se pudo leer /sys/block.</p>", out);
        return;
    }
    struct dirent *de;
    char devs[26][8];
    int n = 0;
    while ((de = readdir(d)) != NULL && n < 26) {
        if (valid_sd_name(de->d_name)) {
            snprintf(devs[n++], 8, "%s", de->d_name);
        }
    }
    closedir(d);

    /* Simple sort sda..sdz */
    for (int i = 0; i < n; i++) {
        for (int j = i + 1; j < n; j++) {
            if (strcmp(devs[i], devs[j]) > 0) {
                char tmp[8];
                memcpy(tmp, devs[i], 8);
                memcpy(devs[i], devs[j], 8);
                memcpy(devs[j], tmp, 8);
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
        snprintf(path, sizeof(path), "/sys/block/%s/device/model", devs[i]);
        read_trimmed(path, model, sizeof(model), "Disco SATA");

        snprintf(path, sizeof(path), "/sys/block/%s/size", devs[i]);
        read_trimmed(path, szbuf, sizeof(szbuf), "0");
        unsigned long long sectors = strtoull(szbuf, NULL, 10);
        double gb = (double)sectors * 512.0 / 1000000000.0;

        parts[0] = '\0';
        int pcnt = 0;
        for (int p = 1; p <= 8; p++) {
            snprintf(path, sizeof(path), "/sys/block/%s/%s%d", devs[i], devs[i], p);
            struct stat st;
            if (stat(path, &st) == 0) {
                char one[16];
                snprintf(one, sizeof(one), "%s%s%d", pcnt ? ", " : "", devs[i], p);
                strncat(parts, one, sizeof(parts) - strlen(parts) - 1);
                pcnt++;
            }
        }
        if (!pcnt) snprintf(parts, sizeof(parts), "Sin particiones (virgen)");

        fprintf(out, "<tr><td><input type='checkbox' name='disk' value='%s' checked></td><td><code>/dev/%s</code></td><td>", devs[i], devs[i]);
        html_escape_append(out, model);
        fprintf(out, "</td><td>%.1f GB</td><td>", gb);
        html_escape_append(out, parts);
        fputs("</td></tr>", out);
    }
    fputs("</tbody></table>", out);
}

static void send_http_resp(int cfd, const char *status, const char *ctype, const char *body, size_t blen) {
    char hdr[512];
    int hlen = snprintf(hdr, sizeof(hdr),
        "HTTP/1.1 %s\r\n"
        "Content-Type: %s\r\n"
        "Content-Length: %zu\r\n"
        "Cache-Control: no-store\r\n"
        "Connection: close\r\n\r\n",
        status, ctype, blen);
    write(cfd, hdr, (size_t)hlen);
    if (blen > 0) write(cfd, body, blen);
}

static void send_redirect(int cfd, const char *loc) {
    char hdr[256];
    int hlen = snprintf(hdr, sizeof(hdr),
        "HTTP/1.1 303 See Other\r\nLocation: %s\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
        loc);
    write(cfd, hdr, (size_t)hlen);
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

static void handle_http_client(int cfd) {
    char req[4096];
    ssize_t n = read(cfd, req, sizeof(req) - 1);
    if (n <= 0) { close(cfd); return; }
    req[n] = '\0';

    char method[16] = {0}, path[128] = {0};
    sscanf(req, "%15s %127s", method, path);

    if (strcmp(method, "GET") == 0 && (strcmp(path, "/favicon.svg") == 0 || strcmp(path, "/favicon.ico") == 0)) {
        send_http_resp(cfd, "200 OK", "image/svg+xml", FAVICON_SVG, strlen(FAVICON_SVG));
        close(cfd);
        return;
    }

    if (strcmp(method, "GET") == 0 && strcmp(path, "/status") == 0) {
        char logbuf[16384];
        FILE *lf = fopen("/tmp/jn-inst.log", "r");
        if (!lf) {
            snprintf(logbuf, sizeof(logbuf), "Esperando inicio...");
        } else {
            fseek(lf, 0, SEEK_END);
            long fsz = ftell(lf);
            if (fsz > (long)(sizeof(logbuf) - 1)) fseek(lf, fsz - (long)(sizeof(logbuf) - 1), SEEK_SET);
            else fseek(lf, 0, SEEK_SET);
            size_t r = fread(logbuf, 1, sizeof(logbuf) - 1, lf);
            logbuf[r] = '\0';
            fclose(lf);
        }
        send_http_resp(cfd, "200 OK", "text/plain; charset=utf-8", logbuf, strlen(logbuf));
        close(cfd);
        return;
    }

    if (strcmp(method, "GET") == 0 && strcmp(path, "/installing") == 0) {
        char *buf = NULL;
        size_t sz = 0;
        FILE *mem = open_memstream(&buf, &sz);
        if (mem) {
            fputs(CSS_HEAD, mem);
            fprintf(mem, "<h1>JecoNAS OS %s — Inicializando NAS</h1>"
                         "<div class='sub'>Particionando discos, creando RAID-1 sistema (<code>/dev/md0</code>) y preparando instalación... El NAS se reiniciará automáticamente al terminar.</div>"
                         "<pre id='log'>Cargando...</pre>"
                         "<div id='phase-msg' class='info' style='display:none;'></div>"
                         "<script>var lastTxt='',t=null,down=false;async function p(){var el=document.getElementById('log');try{var r=await fetch('/status',{cache:'no-store'});if(!r.ok)throw 0;var txt=await r.text();if(txt!==lastTxt){var atB=(el.scrollHeight-el.scrollTop-el.clientHeight)<36;el.textContent=txt;lastTxt=txt;if(atB)el.scrollTop=el.scrollHeight;}if(down){document.getElementById('phase-msg').style.display='none';down=false;}}catch(e){down=true;var m=document.getElementById('phase-msg');m.style.display='block';m.innerHTML='<b>Reiniciando e instalando JecoNAS OS en /dev/md0...</b> El registro anterior queda congelado para que puedas leerlo sin saltos. Espera ~2-3 min o abre el panel cuando termine: <a class=\"btn prim\" style=\"margin-left:8px;\" href=\"https://'+location.hostname+'\">Abrir Panel Web</a>';}}p();t=setInterval(p,1500);</script>"
                         "</div></body></html>", g_ver);
            fclose(mem);
            send_http_resp(cfd, "200 OK", "text/html; charset=utf-8", buf, sz);
            free(buf);
        }
        close(cfd);
        return;
    }

    if (strcmp(method, "POST") == 0 && strcmp(path, "/rescan") == 0) {
        DIR *sd = opendir("/sys/class/scsi_host");
        if (sd) {
            struct dirent *de;
            while ((de = readdir(sd)) != NULL) {
                if (de->d_name[0] == '.') continue;
                char sp[160];
                snprintf(sp, sizeof(sp), "/sys/class/scsi_host/%s/scan", de->d_name);
                int sfd = open(sp, O_WRONLY);
                if (sfd >= 0) { write(sfd, "- - -\n", 6); close(sfd); }
            }
            closedir(sd);
        }
        sleep(2);
        send_redirect(cfd, "/");
        close(cfd);
        return;
    }

    if (strcmp(method, "POST") == 0 && strcmp(path, "/install") == 0) {
        char *body = strstr(req, "\r\n\r\n");
        if (!body) { send_redirect(cfd, "/?err=body"); close(cfd); return; }
        body += 4;
        /* Parse simple form: confirm=yes & disk=sda & disk=sdb ... */
        int confirmed = (strstr(body, "confirm=yes") != NULL);
        char *args[30];
        int argc = 0;
        args[argc++] = "/sbin/jeconas-disk-init";

        char copy[2048];
        snprintf(copy, sizeof(copy), "%s", body);
        char *saveptr = NULL;
        for (char *tok = strtok_r(copy, "&", &saveptr); tok && argc < 28; tok = strtok_r(NULL, "&", &saveptr)) {
            if (strncmp(tok, "disk=", 5) == 0) {
                const char *dn = tok + 5;
                if (valid_sd_name(dn)) {
                    char sp[64];
                    snprintf(sp, sizeof(sp), "/sys/block/%s", dn);
                    struct stat st;
                    if (stat(sp, &st) == 0) {
                        args[argc++] = strdup(dn);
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
        int lk = open("/tmp/.jn_installing", O_CREAT | O_EXCL | O_WRONLY, 0600);
        if (lk < 0) {
            send_redirect(cfd, "/installing");
            close(cfd);
            return;
        }
        close(lk);
        pid_t pid = fork();
        if (pid == 0) {
            int lfd = open("/tmp/jn-inst.log", O_CREAT | O_WRONLY | O_TRUNC, 0644);
            if (lfd >= 0) { dup2(lfd, STDOUT_FILENO); dup2(lfd, STDERR_FILENO); close(lfd); }
            execv("/sbin/jeconas-disk-init", args);
            perror("execv jeconas-disk-init");
            _exit(127);
        }
        send_redirect(cfd, "/installing");
        close(cfd);
        return;
    }

    /* GET / */
    char *buf = NULL;
    size_t sz = 0;
    FILE *mem = open_memstream(&buf, &sz);
    if (mem) {
        int dcnt = 0;
        char ip[64], mac[32];
        get_lan_info(ip, sizeof(ip), mac, sizeof(mac));
        fputs(CSS_HEAD, mem);
        fprintf(mem, "<h1>ReadyNAS RN104 — Asistente de Instalación JecoNAS OS %s</h1>", g_ver);
        fprintf(mem, "<div class='sub'>IP: <code>%s</code> · MAC: <code>%s</code> · Consola de rescate Telnet activa en puerto <code>23</code></div>", ip, mac);
        if (strstr(path, "err=confirm")) {
            fputs("<div class='danger'>Debes seleccionar al menos 1 disco y marcar la casilla de confirmación de borrado.</div>", mem);
        }
        fputs("<div class='warn'>No se encontró ninguna partición de sistema JecoNAS (<code>/dev/md0</code>) en las bahías actuales. Si tus discos tienen datos que deseas conservar, apaga el NAS y vuelve a insertarlos; no se ha modificado ningún disco.</div>", mem);
        fputs("<form method='POST' action='/install'>", mem);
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
        fclose(mem);
        send_http_resp(cfd, "200 OK", "text/html; charset=utf-8", buf, sz);
        free(buf);
    }
    close(cfd);
}

static void lcd_write_2lines(const char *l1, const char *l2) {
    char buf[128];
    int fd = open("/dev/lcd", O_WRONLY);
    if (fd >= 0) {
        int n = snprintf(buf, sizeof(buf), "\033[L+\014%-16.16s\n%-16.16s", l1, l2);
        if (n > 0) (void)!write(fd, buf, (size_t)n);
        close(fd);
    } else if ((fd = open("/proc/LCD", O_WRONLY)) >= 0) {
        int n = snprintf(buf, sizeof(buf), "1 \"%-16.16s\"\n2 \"%-16.16s\"\n", l1, l2);
        if (n > 0) (void)!write(fd, buf, (size_t)n);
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
        int fd = open(devp, O_RDONLY | O_NONBLOCK);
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
            for (size_t b = 0; b < sizeof(keybits); b++) {
                if (keybits[b] != 0) {
                    triggered = 1;
                    break;
                }
            }
        }
        if (triggered) break;
    }

    if (!triggered) {
        int pr = poll(pfds, (nfds_t)nfds, 2500);
        if (pr > 0) {
            for (int i = 0; i < nfds; i++) {
                struct input_event ev;
                while (read(pfds[i].fd, &ev, sizeof(ev)) == (ssize_t)sizeof(ev)) {
                    if (ev.type == EV_KEY && ev.value == 1) triggered = 1;
                }
            }
        }
    }
    if (!triggered) {
        lcd_write_2lines("JecoNAS OS", "Arrancando...");
        for (int i = 0; i < nfds; i++) close(pfds[i].fd);
        return 0;
    }
    for (int i = 0; i < nfds; i++) {
        struct input_event ev;
        while (read(pfds[i].fd, &ev, sizeof(ev)) == (ssize_t)sizeof(ev)) {}
    }

    int idx = 0;
    lcd_write_2lines("JecoNAS BootMenu", labels[idx]);
    for (;;) {
        int r = poll(pfds, (nfds_t)nfds, 3500);
        if (r == 0) break;
        if (r < 0) {
            if (errno == EINTR) continue;
            break;
        }
        int step = 0;
        for (int i = 0; i < nfds; i++) {
            if (!(pfds[i].revents & POLLIN)) continue;
            struct input_event ev;
            while (read(pfds[i].fd, &ev, sizeof(ev)) == (ssize_t)sizeof(ev)) {
                if (ev.type == EV_KEY && ev.value == 1) step = 1;
            }
        }
        if (step) {
            idx = (idx + 1) % 7;
            lcd_write_2lines("JecoNAS BootMenu", labels[idx]);
        }
    }

    if (idx == 4 || idx == 6) {
        lcd_write_2lines(idx == 6 ? "Reset AdminPass?" : "Confirmar Reset?", "Pulsa Backup=SI");
        int conf = 0;
        int r = poll(pfds, (nfds_t)nfds, 5000);
        if (r > 0) {
            for (int i = 0; i < nfds; i++) {
                struct input_event ev;
                while (read(pfds[i].fd, &ev, sizeof(ev)) == (ssize_t)sizeof(ev)) {
                    if (ev.type == EV_KEY && ev.value == 1) conf = 1;
                }
            }
        }
        if (!conf) idx = 0;
    }

    for (int i = 0; i < nfds; i++) close(pfds[i].fd);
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

    int ufd = socket(AF_INET, SOCK_DGRAM, 0);
    int yes = 1;
    setsockopt(ufd, SOL_SOCKET, SO_REUSEADDR, &yes, sizeof(yes));
    struct sockaddr_in uaddr;
    memset(&uaddr, 0, sizeof(uaddr));
    uaddr.sin_family = AF_INET;
    uaddr.sin_addr.s_addr = INADDR_ANY;
    uaddr.sin_port = htons(57750);
    if (bind(ufd, (struct sockaddr *)&uaddr, sizeof(uaddr)) < 0) { close(ufd); ufd = -1; }

    int hfd = socket(AF_INET, SOCK_STREAM, 0);
    setsockopt(hfd, SOL_SOCKET, SO_REUSEADDR, &yes, sizeof(yes));
    struct sockaddr_in haddr;
    memset(&haddr, 0, sizeof(haddr));
    haddr.sin_family = AF_INET;
    haddr.sin_addr.s_addr = INADDR_ANY;
    haddr.sin_port = htons(80);
    if (bind(hfd, (struct sockaddr *)&haddr, sizeof(haddr)) < 0 || listen(hfd, 8) < 0) {
        if (hfd >= 0) close(hfd);
        hfd = -1;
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
                    char ip[64], mac[32], resp[512];
                    get_lan_info(ip, sizeof(ip), mac, sizeof(mac));
                    int n = snprintf(resp, sizeof(resp),
                        "{\"product\":\"JecoNAS\",\"version\":\"%s\",\"fullVersion\":\"%s+armhf\","
                        "\"hostname\":\"jeconas\",\"model\":\"ReadyNAS RN104 (Instalador)\","
                        "\"platform\":\"rn104\",\"arch\":\"armhf\",\"ip\":\"%s\",\"mac\":\"%s\","
                        "\"httpPort\":80,\"httpsPort\":0,\"mode\":\"installer\",\"status\":\"%s\"}",
                        g_ver, g_ver, ip, mac,
                        strcmp(g_state, "nodisks") == 0 ? "Sin discos SATA" : "Disco sin SO (Instalador)");
                    if (n > 0) sendto(ufd, resp, (size_t)n, 0, (struct sockaddr *)&src, slen);
                }
            }
        }
        if (hfd >= 0 && FD_ISSET(hfd, &rfds)) {
            int cfd = accept(hfd, NULL, NULL);
            if (cfd >= 0) handle_http_client(cfd);
        }
    }
    return 0;
}
