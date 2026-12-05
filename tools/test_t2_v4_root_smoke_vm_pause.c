// Tiny bounded pause for the disposable OpenWrt fixture; stock BusyBox omits usleep.
#define _POSIX_C_SOURCE 200809L
#include <errno.h>
#include <stdlib.h>
#include <time.h>

int main(int argc, char **argv) {
    if (argc != 2 || !argv[1][0]) return 2;
    char *end = NULL;
    errno = 0;
    unsigned long usec = strtoul(argv[1], &end, 10);
    if (errno || *end || usec == 0 || usec > 1000000) return 2;
    struct timespec delay = {.tv_sec = usec / 1000000,
                             .tv_nsec = (long)(usec % 1000000) * 1000L};
    while (nanosleep(&delay, &delay) < 0) {
        if (errno != EINTR) return 2;
    }
    return 0;
}
