// A disposable guest's stand-in for cfg80211tool.1. Shared policy is modeled
// in the current test directory. No traffic or radio programming is performed.
#include <signal.h>
#include <stdio.h>
#include <string.h>
#include <unistd.h>

int main(int argc, char **argv) {
    if (argc != 14 || strcmp(argv[1], "-i") || strcmp(argv[2], "ath1") ||
        strcmp(argv[8], "--athnewind") || strcmp(argv[9], "--value0") ||
        (strcmp(argv[10], "0") && strcmp(argv[10], "1"))) return 5;
    if (!strcmp(argv[10], "1") && access("freeze", F_OK) == 0) {
        FILE *frozen = fopen("frozen", "w");
        if (!frozen || fclose(frozen) || raise(SIGSTOP)) return 1;
    }
    FILE *out = fopen("value", "w");
    if (!out) return 1;
    if (fprintf(out, "%s\n", argv[10]) < 0) return 1;
    return fclose(out);
}
