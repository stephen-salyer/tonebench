/* Loads the built plugin the way a host does and tries to break it.
 * Linux:   gcc -O1 -g -fsanitize=address,undefined plugin/test.c -lm
 * Windows: gcc -O2 plugin/test.c, then run it with the path of the DLL. */
#ifdef _WIN32
#include <windows.h>
#endif
#include "vstplugin.c"

#define CHECK(c) do { if (!(c)) { printf("FAILED line %d: %s\n", __LINE__, #c); return 1; } } while (0)
#define N 48000
static float L[N], R[N], A[N], B[N];

static void run(AEffect *e, int block) {
    for (int o = 0; o < N; o += block) {
        int n = N - o < block ? N - o : block;
        float *in[2] = {L + o, R + o}, *out[2] = {A + o, B + o};
        e->processReplacing(e, in, out, n);
    }
}
static float peak_db(const float *x, int from) {
    float m = 1e-9f;
    for (int i = from; i < N; i++) if (fabsf(x[i]) > m) m = fabsf(x[i]);
    return 20 * log10f(m);
}
static void sine(float db) { for (int i = 0; i < N; i++) L[i] = R[i] = powf(10, db / 20) * sinf(i * 0.1309f); }
static void set(AEffect *e, const char *s) { e->dispatcher(e, effSetChunk, 0, (intptr_t)strlen(s), (void *)s, 0); }

int main(int argc, char **argv) {
    AEffect *(*create)(HostCallback) = VSTPluginMain;
#ifdef _WIN32
    if (argc > 1) {
        HMODULE h = LoadLibraryA(argv[1]);
        CHECK(h);
        create = (void *)GetProcAddress(h, "VSTPluginMain");
        CHECK(create);
        CHECK(GetProcAddress(h, "main"));
    }
#else
    (void)argc; (void)argv;
#endif
    AEffect *e = create(NULL);
    CHECK(e && e->magic == kMagic && e->numInputs == 2 && e->numOutputs == 2);
    e->dispatcher(e, effSetSampleRate, 0, 0, NULL, 48000.f);

    /* level: 4:1 above -20 dB */
    set(e, "TBD1 on=1 thr=-20 ratio=4 att=5 rel=100 knee=0 makeup=0 ceil=0 lim=0");
    sine(-40); run(e, 512); CHECK(fabsf(peak_db(A, N / 2) + 40) < 0.2f);
    sine(-8);  run(e, 512); CHECK(fabsf(peak_db(A, N / 2) + 17) < 1.5f);

    /* the limiter's ceiling always holds */
    set(e, "TBD1 on=1 thr=-30 ratio=2 att=200 rel=50 knee=6 makeup=24 ceil=-1 lim=1");
    for (int i = 0; i < N; i++) L[i] = R[i] = (i % 4800 < 200 ? 1.f : .05f) * sinf(i * .13f);
    run(e, 480); CHECK(peak_db(A, 0) <= -0.99f);

    /* off means untouched */
    set(e, "TBD1 on=0"); run(e, 100); CHECK(!memcmp(L, A, sizeof L));

    /* bad samples from another program must not stick */
    set(e, "TBD1 on=1 thr=-20 ratio=4 att=5 rel=100 knee=6 makeup=6 ceil=-1 lim=1");
    sine(-20); L[100] = NAN; R[200] = INFINITY; L[300] = -INFINITY; L[400] = 1e30f;
    run(e, 64);
    for (int i = 0; i < N; i++) CHECK(isfinite(A[i]) && isfinite(B[i]) && fabsf(A[i]) <= 1.f);
    CHECK(peak_db(A, N / 2) > -25);

    /* nonsense settings and odd sizes */
    srand(1); sine(-20);
    for (int k = 0; k < 3000; k++) {
        char s[600]; int n = rand() % 600;
        for (int i = 0; i < n; i++) s[i] = "TBD1 onthrratioattrel=-.0123456789einfa\n"[rand() % 40];
        if (n > 5) memcpy(s, "TBD1 ", 5);
        e->dispatcher(e, effSetChunk, 0, n, s, 0);
        e->dispatcher(e, effSetSampleRate, 0, 0, NULL, (float)(rand() % 200000) - 1000);
        e->setParameter(e, rand() % 12 - 1, (float)rand() / RAND_MAX * 3 - 1);
        float *in[2] = {L, R}, *out[2] = {A, B};
        int len = rand() % 700;
        e->processReplacing(e, in, out, len);
        for (int i = 0; i < len; i++) CHECK(isfinite(A[i]) && isfinite(B[i]));
        char name[64]; void *chunk;
        for (int p = -1; p < 11; p++) { e->dispatcher(e, effGetParamName, p, 0, name, 0); e->dispatcher(e, effGetParamDisplay, p, 0, name, 0); }
        CHECK(e->dispatcher(e, effGetChunk, 0, 0, &chunk, 0) > 0);
    }
    set(e, "TBD1 thr=nan ratio=nan att=inf rel=-inf makeup=nan");
    sine(-10); run(e, 512); for (int i = 0; i < N; i++) CHECK(isfinite(A[i]));

    /* start and stop many times, as happens when presets change */
    for (int i = 0; i < 2000; i++) { AEffect *x = create(NULL); x->dispatcher(x, effMainsChanged, 0, 1, NULL, 0); x->dispatcher(x, effClose, 0, 0, NULL, 0); }
    e->dispatcher(e, effClose, 0, 0, NULL, 0);
    puts("plugin ok");
    return 0;
}
