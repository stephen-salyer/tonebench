/* Tonebench Dynamics - minimal VST2-ABI effect wrapper (clean-room, no SDK).
 * Equalizer APO loads this DLL via:  VSTPlugin: Library "<path>" ChunkData "<base64>"
 * The chunk is the plain-text settings string from dynamics.h. */
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <xmmintrin.h>
#include "dynamics.h"

#ifdef _WIN32
#define EXPORT __declspec(dllexport)
#else
#define EXPORT __attribute__((visibility("default")))
#endif

typedef struct AEffect AEffect;
typedef intptr_t (*HostCallback)(AEffect *, int32_t, int32_t, intptr_t, void *, float);
typedef intptr_t (*DispatcherProc)(AEffect *, int32_t, int32_t, intptr_t, void *, float);
typedef void (*ProcessProc)(AEffect *, float **, float **, int32_t);
typedef void (*ProcessDoubleProc)(AEffect *, double **, double **, int32_t);
typedef void (*SetParameterProc)(AEffect *, int32_t, float);
typedef float (*GetParameterProc)(AEffect *, int32_t);

struct AEffect {
    int32_t magic;
    DispatcherProc dispatcher;
    ProcessProc process;
    SetParameterProc setParameter;
    GetParameterProc getParameter;
    int32_t numPrograms;
    int32_t numParams;
    int32_t numInputs;
    int32_t numOutputs;
    int32_t flags;
    intptr_t resvd1;
    intptr_t resvd2;
    int32_t initialDelay;
    int32_t realQualities;
    int32_t offQualities;
    float ioRatio;
    void *object;
    void *user;
    int32_t uniqueID;
    int32_t version;
    ProcessProc processReplacing;
    ProcessDoubleProc processDoubleReplacing;
    char future[56];
};

#define FOURCC(a,b,c,d) (((int32_t)(a) << 24) | ((int32_t)(b) << 16) | ((int32_t)(c) << 8) | (int32_t)(d))
#define kMagic FOURCC('V','s','t','P')

enum {
    effOpen = 0, effClose = 1, effSetProgram = 2, effGetProgram = 3,
    effGetProgramName = 5, effGetParamLabel = 6, effGetParamDisplay = 7,
    effGetParamName = 8, effSetSampleRate = 10, effSetBlockSize = 11,
    effMainsChanged = 12, effGetChunk = 23, effSetChunk = 24,
    effCanBeAutomated = 26, effGetPlugCategory = 35,
    effGetEffectName = 45, effGetVendorString = 47, effGetProductString = 48,
    effGetVendorVersion = 49, effCanDo = 51, effGetTailSize = 52, effGetVstVersion = 58
};
enum { flagCanReplacing = 1 << 4, flagProgramChunks = 1 << 5 };
enum { kPlugCategEffect = 1 };

enum { P_ON, P_THR, P_RATIO, P_ATT, P_REL, P_KNEE, P_MAKEUP, P_CEIL, P_LIM, P_COUNT };
static const char *kParamNames[P_COUNT] = {
    "Enabled", "Threshold", "Ratio", "Attack", "Release", "Knee", "Makeup", "Ceiling", "Limiter"
};
static const char *kParamLabels[P_COUNT] = { "", "dB", ":1", "ms", "ms", "dB", "dB", "dB", "" };

typedef struct {
    AEffect fx;
    TbDynamics dyn;
    char chunk[512];
} Plugin;

static Plugin *P(AEffect *e) { return (Plugin *)e->object; }

static void copy_str(void *dst, const char *src, size_t cap) {
    strncpy((char *)dst, src, cap - 1);
    ((char *)dst)[cap - 1] = 0;
}

/* normalized <-> real parameter mapping */
static float param_get(TbSettings *s, int i) {
    switch (i) {
    case P_ON: return s->enabled ? 1.f : 0.f;
    case P_THR: return (s->threshold + 60.f) / 60.f;
    case P_RATIO: return (s->ratio - 1.f) / 19.f;
    case P_ATT: return (s->attack_ms - 0.1f) / 199.9f;
    case P_REL: return (s->release_ms - 5.f) / 1995.f;
    case P_KNEE: return s->knee_db / 24.f;
    case P_MAKEUP: return s->makeup_db / 24.f;
    case P_CEIL: return (s->ceiling_db + 12.f) / 12.f;
    case P_LIM: return s->limiter_on ? 1.f : 0.f;
    }
    return 0.f;
}
static void param_set(TbSettings *s, int i, float v) {
    v = tb_clampf(v, 0.f, 1.f);
    switch (i) {
    case P_ON: s->enabled = v >= 0.5f; break;
    case P_THR: s->threshold = -60.f + v * 60.f; break;
    case P_RATIO: s->ratio = 1.f + v * 19.f; break;
    case P_ATT: s->attack_ms = 0.1f + v * 199.9f; break;
    case P_REL: s->release_ms = 5.f + v * 1995.f; break;
    case P_KNEE: s->knee_db = v * 24.f; break;
    case P_MAKEUP: s->makeup_db = v * 24.f; break;
    case P_CEIL: s->ceiling_db = -12.f + v * 12.f; break;
    case P_LIM: s->limiter_on = v >= 0.5f; break;
    }
}
static void param_display(TbSettings *s, int i, char *out) {
    char b[32];
    switch (i) {
    case P_ON: snprintf(b, sizeof b, "%s", s->enabled ? "On" : "Off"); break;
    case P_THR: snprintf(b, sizeof b, "%.1f", s->threshold); break;
    case P_RATIO: snprintf(b, sizeof b, "%.1f", s->ratio); break;
    case P_ATT: snprintf(b, sizeof b, "%.1f", s->attack_ms); break;
    case P_REL: snprintf(b, sizeof b, "%.0f", s->release_ms); break;
    case P_KNEE: snprintf(b, sizeof b, "%.1f", s->knee_db); break;
    case P_MAKEUP: snprintf(b, sizeof b, "%.1f", s->makeup_db); break;
    case P_CEIL: snprintf(b, sizeof b, "%.1f", s->ceiling_db); break;
    case P_LIM: snprintf(b, sizeof b, "%s", s->limiter_on ? "On" : "Off"); break;
    default: b[0] = 0;
    }
    copy_str(out, b, 8); /* kVstMaxParamStrLen = 8 */
}

static intptr_t dispatcher(AEffect *e, int32_t op, int32_t idx, intptr_t val, void *ptr, float opt) {
    Plugin *p = P(e);
    (void)opt;
    switch (op) {
    case effOpen: return 0;
    case effClose: free(p); return 0;
    case effSetSampleRate: p->dyn.sample_rate = opt; tb_update(&p->dyn); return 0;
    case effSetBlockSize: return 0;
    case effMainsChanged: p->dyn.gr_db = 0.f; p->dyn.lim_gain = 1.f; return 0;
    case effGetProgram: return 0;
    case effGetProgramName: copy_str(ptr, "Default", 24); return 0;
    case effGetParamName: if (idx >= 0 && idx < P_COUNT) copy_str(ptr, kParamNames[idx], 8); return 0;
    case effGetParamLabel: if (idx >= 0 && idx < P_COUNT) copy_str(ptr, kParamLabels[idx], 8); return 0;
    case effGetParamDisplay: if (idx >= 0 && idx < P_COUNT) param_display(&p->dyn.s, idx, (char *)ptr); return 0;
    case effCanBeAutomated: return 1;
    case effGetChunk: {
        int n = tb_settings_to_text(&p->dyn.s, p->chunk, sizeof p->chunk);
        *(void **)ptr = p->chunk;
        return n;
    }
    case effSetChunk: {
        if (!ptr || val <= 0) return 0;
        TbSettings s = p->dyn.s;
        tb_settings_from_text(&s, (const char *)ptr, (int)val);
        p->dyn.s = s;
        tb_update(&p->dyn);
        return 1;
    }
    case effGetPlugCategory: return kPlugCategEffect;
    case effGetEffectName: copy_str(ptr, "Tonebench Dynamics", 32); return 1;
    case effGetVendorString: copy_str(ptr, "Tonebench", 64); return 1;
    case effGetProductString: copy_str(ptr, "Tonebench Dynamics", 64); return 1;
    case effGetVendorVersion: return 1000;
    case effCanDo: return 0;
    case effGetTailSize: return 1;
    case effGetVstVersion: return 2400;
    }
    return 0;
}

static void set_parameter(AEffect *e, int32_t i, float v) {
    Plugin *p = P(e);
    if (i < 0 || i >= P_COUNT) return;
    param_set(&p->dyn.s, i, v);
    tb_update(&p->dyn);
}
static float get_parameter(AEffect *e, int32_t i) {
    Plugin *p = P(e);
    if (i < 0 || i >= P_COUNT) return 0.f;
    return param_get(&p->dyn.s, i);
}

static void process_replacing(AEffect *e, float **in, float **out, int32_t n) {
    unsigned int csr = _mm_getcsr();
    _mm_setcsr(csr | 0x8040); /* flush denormals to zero */
    tb_process(&P(e)->dyn, in[0], in[1], out[0], out[1], n);
    _mm_setcsr(csr);
}
static void process_accumulating(AEffect *e, float **in, float **out, int32_t n) {
    /* legacy: add processed signal to output */
    float tmpL[1024], tmpR[1024];
    int off = 0;
    while (off < n) {
        int k = n - off > 1024 ? 1024 : n - off;
        tb_process(&P(e)->dyn, in[0] + off, in[1] + off, tmpL, tmpR, k);
        for (int i = 0; i < k; i++) { out[0][off + i] += tmpL[i]; out[1][off + i] += tmpR[i]; }
        off += k;
    }
}

EXPORT AEffect *VSTPluginMain(HostCallback host) {
    (void)host;
    Plugin *p = (Plugin *)calloc(1, sizeof(Plugin));
    if (!p) return NULL;
    tb_init(&p->dyn, 48000.f);
    AEffect *e = &p->fx;
    e->magic = kMagic;
    e->dispatcher = dispatcher;
    e->process = process_accumulating;
    e->setParameter = set_parameter;
    e->getParameter = get_parameter;
    e->numPrograms = 1;
    e->numParams = P_COUNT;
    e->numInputs = 2;
    e->numOutputs = 2;
    e->flags = flagCanReplacing | flagProgramChunks;
    e->ioRatio = 1.f;
    e->object = p;
    e->uniqueID = FOURCC('T','b','D','y');
    e->version = 1000;
    e->processReplacing = process_replacing;
    return e;
}

/* Some hosts look up "main" (legacy name); mingw exports it via the .def file. */
EXPORT AEffect *VSTPluginMain_legacy(HostCallback host) { return VSTPluginMain(host); }
