/* Disposable OpenWrt VM-only stat(2) formatter subset; never use on T2. */
#include <errno.h>
#include <inttypes.h>
#include <stdio.h>
#include <string.h>
#include <sys/stat.h>

int main(int argc, char **argv) {
    struct stat st;
    if (argc != 4 || (strcmp(argv[1], "-c") && strcmp(argv[1], "-Lc"))) return 2;
    if ((strcmp(argv[1], "-Lc") == 0 ? stat(argv[3], &st) : lstat(argv[3], &st)) != 0) {
        fprintf(stderr, "vm_stat_errno=%d\n", errno);
        return 2;
    }
    const char *format = argv[2];
    if (strcmp(format, "%a:%u:%h") == 0)
        printf("%o:%ju:%ju\n", (unsigned)(st.st_mode & 07777), (uintmax_t)st.st_uid, (uintmax_t)st.st_nlink);
    else if (strcmp(format, "%a") == 0)
        printf("%o\n", (unsigned)(st.st_mode & 07777));
    else if (strcmp(format, "%d") == 0)
        printf("%ju\n", (uintmax_t)st.st_dev);
    else if (strcmp(format, "%i") == 0)
        printf("%ju\n", (uintmax_t)st.st_ino);
    else if (strcmp(format, "%d:%i") == 0)
        printf("%ju:%ju\n", (uintmax_t)st.st_dev, (uintmax_t)st.st_ino);
    else return 2;
    return fflush(stdout) == 0 ? 0 : 2;
}
