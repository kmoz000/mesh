#define main clock_leaf_main
#include "t2-matched-clock-leaf.c"
#undef main

#include <assert.h>

int main(void) {
    const char valid[] = "01234567-89ab-cdef-0123-456789abcdef\n";
    char out[37];
    assert(parse_boot_bytes(valid, 37, out) == 0);
    assert(strcmp(out, "01234567-89ab-cdef-0123-456789abcdef") == 0);
    assert(parse_boot_bytes(valid, 36, out) != 0);
    assert(parse_boot_bytes(valid, 38, out) != 0);

    char invalid[sizeof(valid)];
    memcpy(invalid, valid, sizeof(valid));
    invalid[8] = 'x';
    assert(parse_boot_bytes(invalid, 37, out) != 0);
    memcpy(invalid, valid, sizeof(valid));
    invalid[35] = 'F';
    assert(parse_boot_bytes(invalid, 37, out) != 0);
    memcpy(invalid, valid, sizeof(valid));
    invalid[36] = 'x';
    assert(parse_boot_bytes(invalid, 37, out) != 0);
    return 0;
}
