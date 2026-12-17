#define _POSIX_C_SOURCE 200809L
#include <brotli/encode.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <time.h>

static int64_t now(void) {
    struct timespec t;
    if (clock_gettime(CLOCK_MONOTONIC, &t)) abort();
    return t.tv_sec * INT64_C(1000000000) + t.tv_nsec;
}

int main(int argc, char **argv) {
    if (argc != 5) return 1;
    int q = atoi(argv[2]), count = atoi(argv[3]);
    size_t size = strtoull(argv[4], NULL, 10);
    size_t cap = BrotliEncoderMaxCompressedSize(size), len = 0;
    uint8_t *src = malloc(size), *dst = malloc(cap);
    if (!src || !dst || fread(src, 1, size, stdin) != size) return 1;
    for (int i = 0; i < count; ++i) {
        len = cap;
        int64_t start = now();
        if (!BrotliEncoderCompress(q, 22, BROTLI_MODE_GENERIC, size, src, &len, dst)) return 1;
        fprintf(stderr, "%lld\n", (long long)(now() - start));
    }
    return fwrite(dst, 1, len, stdout) != len;
}
