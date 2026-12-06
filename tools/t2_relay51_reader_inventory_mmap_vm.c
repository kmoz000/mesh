/* Disposable VM-only reader to expose a real /proc/PID/maps dev:ino row. */
#include <fcntl.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <unistd.h>

int main(int argc, char **argv) {
    if (argc != 2 || geteuid() != 0) return 3;
    int fd = open(argv[1], O_RDONLY | O_NOFOLLOW | O_CLOEXEC);
    if (fd < 0) return 3;
    struct stat st;
    if (fstat(fd, &st) || !S_ISREG(st.st_mode) || st.st_size < 4096) return 3;
    void *p = mmap(NULL, 4096, PROT_READ, MAP_PRIVATE, fd, 0);
    if (p == MAP_FAILED) return 3;
    if (((volatile unsigned char *)p)[0] != 'A') return 3;
    puts("mmap_reader_ready");
    fflush(stdout);
    sleep(32); /* Exceeds the fixture's 20 s bounded scan. */
    munmap(p, 4096);
    close(fd);
    return 0;
}
