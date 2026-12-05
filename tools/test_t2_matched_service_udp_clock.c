// Synthetic clock-mode test. Build/run only in reviewed hosted test job.
#define socket forbidden_socket
#define if_nametoindex forbidden_if_nametoindex
#define main udp_main
#include "t2-matched-service-udp.c"
#undef main
#undef socket
#undef if_nametoindex

static unsigned socket_calls;
static unsigned ifindex_calls;
int forbidden_socket(int domain, int type, int protocol) {
    (void)domain; (void)type; (void)protocol;
    socket_calls++;
    errno = EPERM;
    return -1;
}
unsigned forbidden_if_nametoindex(const char *name) {
    (void)name;
    ifindex_calls++;
    return 0;
}

int main(void) {
    FILE *capture = tmpfile();
    if (!capture) return 1;
    int original = dup(STDOUT_FILENO);
    if (original < 0 || dup2(fileno(capture), STDOUT_FILENO) < 0) return 2;
    char *args[] = {"t2-matched-service-udp", "clock", NULL};
    int result = udp_main(2, args);
    if (fflush(stdout) || dup2(original, STDOUT_FILENO) < 0) return 3;
    close(original);
    if (fseek(capture, 0, SEEK_SET)) return 4;
    char line[64];
    if (!fgets(line, sizeof(line), capture) || fgetc(capture) != EOF) return 5;
    fclose(capture);
    errno = 0;
    char *end = NULL;
    long long ns = strtoll(line, &end, 10);
    if (errno || ns <= 0 || end == line || end[0] != '\n' || end[1] != '\0' ||
        result != 0 ||
        socket_calls != 0 || ifindex_calls != 0) return 6;
    puts("udp_clock_no_socket=passed");
    return 0;
}
