#define _POSIX_C_SOURCE 200809L
#include <brotli/decode.h>
#include <brotli/encode.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

static int64_t now(void) {
    struct timespec t;
    if (clock_gettime(CLOCK_MONOTONIC, &t)) abort();
    return (int64_t)t.tv_sec * INT64_C(1000000000) + t.tv_nsec;
}

// Like Go Write + Close: no size hint, one input chunk, then finish.
static int stream(int quality, size_t size, const uint8_t *src, size_t *len, uint8_t *dst) {
    BrotliEncoderState *s = BrotliEncoderCreateInstance(NULL, NULL, NULL);
    if (!s) return 0;
    size_t avail = *len;
    int ok = BrotliEncoderSetParameter(s, BROTLI_PARAM_QUALITY, quality) &&
             BrotliEncoderSetParameter(s, BROTLI_PARAM_LGWIN, 22);
    while (ok && !BrotliEncoderIsFinished(s)) {
        BrotliEncoderOperation op = size ? BROTLI_OPERATION_PROCESS : BROTLI_OPERATION_FINISH;
        ok = avail && BrotliEncoderCompressStream(s, op, &size, &src, &avail, &dst, NULL);
    }
    *len -= avail;
    BrotliEncoderDestroyInstance(s);
    return ok;
}

int main(int argc, char **argv) {
    if (argc != 7) return 1;
    int mode_decode = strcmp(argv[1], "decode") == 0;
    int param = atoi(argv[3]), count = atoi(argv[4]);
    size_t size = strtoull(argv[5], NULL, 10);
    size_t out_size = strtoull(argv[6], NULL, 10);
    uint8_t *src = malloc(size);
    if (!src || fread(src, 1, size, stdin) != size) return 1;

    if (!mode_decode) {
        int streaming = strcmp(argv[2], "c-stream") == 0;
        size_t cap = streaming ? size * 2 + 1024 : BrotliEncoderMaxCompressedSize(size);
        size_t len = 0;
        uint8_t *dst = malloc(cap);
        if (!dst) return 1;
        for (int i = 0; i < count; ++i) {
            len = cap;
            int64_t start = now();
            if (streaming) {
                if (!stream(param, size, src, &len, dst)) return 1;
            } else if (!BrotliEncoderCompress(param, 22, BROTLI_MODE_GENERIC, size, src, &len, dst)) return 1;
            fprintf(stderr, "%lld\n", (long long)(now() - start));
        }
        return fwrite(dst, 1, len, stdout) != len;
    }

    uint8_t *dst = malloc(out_size);
    if (!dst) return 1;
    size_t decoded_size = 0;
    for (int i = 0; i < count; ++i) {
        decoded_size = out_size;
        int64_t start = now();
        if (BrotliDecoderDecompress(size, src, &decoded_size, dst) != BROTLI_DECODER_RESULT_SUCCESS) return 1;
        fprintf(stderr, "%lld\n", (long long)(now() - start));
    }
    return fwrite(dst, 1, decoded_size, stdout) != decoded_size;
}
