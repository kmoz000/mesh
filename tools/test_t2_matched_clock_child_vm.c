// Disposable VM-only child for clock-leaf fault cases.
#include <signal.h>
#include <stdio.h>
#include <string.h>
#include <unistd.h>
#ifndef MOCK_MODE
#define MOCK_MODE 0
#endif
int main(int argc, char **argv) {
    if (argc != 2 || strcmp(argv[1], "clock")) return 2;
#if MOCK_MODE == 0
    return puts("123456789") < 0 || fflush(stdout) ? 2 : 0;
#elif MOCK_MODE == 1
    char block[1024];
    memset(block, 'x', sizeof(block));
    for (;;) if (write(STDOUT_FILENO, block, sizeof(block)) < 0) return 3;
#elif MOCK_MODE == 2
    for (;;) pause();
#elif MOCK_MODE == 3
    signal(SIGTERM, SIG_IGN);
    for (;;) pause();
#else
#error unknown MOCK_MODE
#endif
}
