/* Disposable QEMU-only stat subset. Never copy to T2. */
#include <errno.h>
#include <inttypes.h>
#include <stdio.h>
#include <string.h>
#include <sys/stat.h>

int main(int argc, char **argv) {
    struct stat st;
    int follow;
    if (argc != 4 || (strcmp(argv[1], "-c") && strcmp(argv[1], "-Lc"))) {
        fputs("vm_stat_error=argv\n", stderr);
        return 2;
    }
    follow = strcmp(argv[1], "-Lc") == 0;
    if ((follow ? stat(argv[3], &st) : lstat(argv[3], &st)) != 0) {
        fprintf(stderr, "vm_stat_error=read errno=%d\n", errno);
        return 2;
    }
    if (strcmp(argv[2], "%u:%a:%h") == 0) {
        printf("%ju:%o:%ju\n", (uintmax_t)st.st_uid,
               (unsigned)(st.st_mode & 07777), (uintmax_t)st.st_nlink);
    } else if (strcmp(argv[2], "%d:%i:%s:%h:%u") == 0) {
        printf("%ju:%ju:%ju:%ju:%ju\n", (uintmax_t)st.st_dev,
               (uintmax_t)st.st_ino, (uintmax_t)st.st_size,
               (uintmax_t)st.st_nlink, (uintmax_t)st.st_uid);
    } else if (strcmp(argv[2], "%d:%i") == 0) {
        printf("%ju:%ju\n", (uintmax_t)st.st_dev, (uintmax_t)st.st_ino);
    } else if (strcmp(argv[2], "%s") == 0) {
        printf("%ju\n", (uintmax_t)st.st_size);
    } else {
        fputs("vm_stat_error=format\n", stderr);
        return 2;
    }
    return fflush(stdout) == 0 ? 0 : 2;
}
