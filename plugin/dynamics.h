/* Tonebench Dynamics - stereo-linked compressor + peak limiter.
 * Pure DSP, no host dependencies, so it can be unit-tested natively. */
#ifndef TB_DYNAMICS_H
#define TB_DYNAMICS_H

#include <math.h>
#include <stdio.h>
#include <string.h>
#include <stdlib.h>

typedef struct {
    /* user settings */
    int   enabled;      /* 0 = bypass */
    float threshold;    /* dBFS, -60..0 */
    float ratio;        /* 1..20 */
    float attack_ms;    /* 0.1..200 */
    float release_ms;   /* 5..2000 */
    float knee_db;      /* 0..24 */
    float makeup_db;    /* 0..24 */
    float ceiling_db;   /* limiter ceiling, -12..0 */
    int   limiter_on;
} TbSettings;

typedef struct {
    TbSettings s;
    float sample_rate;
    /* derived */
    float att_coef, rel_coef, lim_rel_coef;
    float makeup_lin, ceiling_lin;
    /* state */
    float gr_db;        /* current compressor gain reduction (<= 0) */
    float lim_gain;     /* current limiter gain (<= 1) */
    float last_gr_db;   /* for metering */
} TbDynamics;

static void tb_default_settings(TbSettings *s) {
    s->enabled = 1;
    s->threshold = -18.0f;
    s->ratio = 3.0f;
    s->attack_ms = 10.0f;
    s->release_ms = 150.0f;
    s->knee_db = 6.0f;
    s->makeup_db = 4.0f;
    s->ceiling_db = -1.0f;
    s->limiter_on = 1;
}

static float tb_clampf(float v, float lo, float hi) { return !(v >= lo) ? lo : (v > hi ? hi : v); /* NaN -> lo */ }

static void tb_sanitize(TbSettings *s) {
    s->threshold  = tb_clampf(s->threshold, -60.f, 0.f);
    s->ratio      = tb_clampf(s->ratio, 1.f, 20.f);
    s->attack_ms  = tb_clampf(s->attack_ms, 0.1f, 200.f);
    s->release_ms = tb_clampf(s->release_ms, 5.f, 2000.f);
    s->knee_db    = tb_clampf(s->knee_db, 0.f, 24.f);
    s->makeup_db  = tb_clampf(s->makeup_db, 0.f, 24.f);
    s->ceiling_db = tb_clampf(s->ceiling_db, -12.f, 0.f);
}

static void tb_update(TbDynamics *d) {
    tb_sanitize(&d->s);
    float sr = d->sample_rate > 1000.f ? d->sample_rate : 48000.f;
    d->att_coef = expf(-1.0f / (0.001f * d->s.attack_ms * sr));
    d->rel_coef = expf(-1.0f / (0.001f * d->s.release_ms * sr));
    d->lim_rel_coef = expf(-1.0f / (0.001f * 60.0f * sr));
    d->makeup_lin = powf(10.f, d->s.makeup_db / 20.f);
    d->ceiling_lin = powf(10.f, d->s.ceiling_db / 20.f);
}

static void tb_init(TbDynamics *d, float sr) {
    memset(d, 0, sizeof(*d));
    tb_default_settings(&d->s);
    d->sample_rate = sr;
    d->lim_gain = 1.f;
    tb_update(d);
}

/* static gain curve: returns desired gain change in dB (<= 0) for a level in dB */
static float tb_curve(const TbSettings *s, float level_db) {
    float over = level_db - s->threshold;
    float slope = 1.f - 1.f / s->ratio;
    float k = s->knee_db;
    if (k > 0.f && 2.f * over > -k && 2.f * over < k) {
        float x = over + k * 0.5f;
        return -slope * x * x / (2.f * k);
    }
    if (over <= 0.f) return 0.f;
    return -slope * over;
}

/* Process n frames of stereo audio in place-safe manner (in and out may alias). */
static void tb_process(TbDynamics *d, const float *inL, const float *inR,
                       float *outL, float *outR, int n) {
    if (!d->s.enabled) {
        if (outL != inL) memmove(outL, inL, sizeof(float) * n);
        if (outR != inR) memmove(outR, inR, sizeof(float) * n);
        d->last_gr_db = 0.f;
        return;
    }
    float gr = d->gr_db, lg = d->lim_gain, peak_gr = 0.f;
    for (int i = 0; i < n; i++) {
        float l = inL[i], r = inR[i];
        /* one bad sample from another program must not stick in the state */
        if (!(fabsf(l) < 1e6f)) l = 0.f;
        if (!(fabsf(r) < 1e6f)) r = 0.f;
        float a = fabsf(l), b = fabsf(r);
        float pk = a > b ? a : b;
        float lvl_db = pk > 1e-6f ? 20.f * log10f(pk) : -120.f;
        float target = tb_curve(&d->s, lvl_db);
        /* gain reduction smoothing: moving more negative = attack */
        float c = target < gr ? d->att_coef : d->rel_coef;
        gr = target + c * (gr - target);
        if (gr < peak_gr) peak_gr = gr;
        float g = powf(10.f, gr / 20.f) * d->makeup_lin;
        l *= g; r *= g;
        if (d->s.limiter_on) {
            float m = fabsf(l) > fabsf(r) ? fabsf(l) : fabsf(r);
            float need = m > d->ceiling_lin ? d->ceiling_lin / m : 1.f;
            if (need < lg) lg = need;                       /* instant attack */
            else lg = need + d->lim_rel_coef * (lg - need); /* smooth release */
            l *= lg; r *= lg;
        }
        outL[i] = l; outR[i] = r;
    }
    if (fabsf(gr) < 1e-9f) gr = 0.f;
    d->gr_db = gr; d->lim_gain = lg; d->last_gr_db = peak_gr;
}

/* ---- settings <-> text ("chunk") ----
 * Format: "TBD1 on=1 thr=-18 ratio=3 att=10 rel=150 knee=6 makeup=4 ceil=-1 lim=1" */
static int tb_settings_to_text(const TbSettings *s, char *buf, int cap) {
    return snprintf(buf, cap,
        "TBD1 on=%d thr=%.2f ratio=%.2f att=%.2f rel=%.2f knee=%.2f makeup=%.2f ceil=%.2f lim=%d",
        s->enabled, s->threshold, s->ratio, s->attack_ms, s->release_ms,
        s->knee_db, s->makeup_db, s->ceiling_db, s->limiter_on);
}

static void tb_settings_from_text(TbSettings *s, const char *txt, int len) {
    char buf[512];
    if (len < 0) len = (int)strlen(txt);
    if (len > (int)sizeof(buf) - 1) len = sizeof(buf) - 1;
    memcpy(buf, txt, len); buf[len] = 0;
    if (strncmp(buf, "TBD1", 4) != 0) return;
    char *p = buf + 4;
    while (*p) {
        while (*p == ' ' || *p == '\t' || *p == '\r' || *p == '\n') p++;
        if (!*p) break;
        char *tok = p;
        while (*p && *p != ' ' && *p != '\t' && *p != '\r' && *p != '\n') p++;
        if (*p) *p++ = 0;
        char *eq = strchr(tok, '=');
        if (eq) {
            *eq = 0; float v = (float)atof(eq + 1);
            if (!strcmp(tok, "on")) s->enabled = v != 0.f;
            else if (!strcmp(tok, "thr")) s->threshold = v;
            else if (!strcmp(tok, "ratio")) s->ratio = v;
            else if (!strcmp(tok, "att")) s->attack_ms = v;
            else if (!strcmp(tok, "rel")) s->release_ms = v;
            else if (!strcmp(tok, "knee")) s->knee_db = v;
            else if (!strcmp(tok, "makeup")) s->makeup_db = v;
            else if (!strcmp(tok, "ceil")) s->ceiling_db = v;
            else if (!strcmp(tok, "lim")) s->limiter_on = v != 0.f;
        }
    }
    tb_sanitize(s);
}

#endif
