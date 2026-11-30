/* Keep an experiment's foreground hostapd tied to its directly spawning ash. */
#define _GNU_SOURCE
#include <errno.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/prctl.h>
#include <unistd.h>

int main(int argc, char **argv) {
    if (argc != 3) return 2;
    char *end = NULL;
    long parent = strtol(argv[1], &end, 10);
    if (!end || *end || parent <= 1 || getppid() != parent) return 1;
    if (prctl(PR_SET_PDEATHSIG, SIGKILL) || getppid() != parent) return 1;
    if (strcmp(argv[2], "serve") == 0) {
        execl("/bin/sh", "sh", "/tmp/camesh-split-wds-join/front-bss", "serve", (char *)NULL);
        perror("exec AP pair supervisor");
        return 1;
    }
    if (strncmp(argv[2], "ath", 3)) return 2;
    long unit = strtol(argv[2] + 3, &end, 10);
    char expected[16];
    snprintf(expected, sizeof(expected), "ath%ld", unit);
    if (*end || unit < 4 || unit > 31 || strcmp(expected, argv[2])) return 2;
    char config[96];
    snprintf(config, sizeof(config), "/var/run/wmeshd-root-ap-%s/hostapd.conf", expected);
    execl("/usr/sbin/hostapd", "hostapd", config, (char *)NULL);
    perror("exec hostapd");
    return 1;
}
