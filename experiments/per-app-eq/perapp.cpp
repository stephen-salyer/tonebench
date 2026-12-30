// Experiment: can one app get its own EQ without a driver? Not part of Tonebench.
//   perapp tone HZ SECONDS [raw]     plays a tone (HZ 0: a click every half second)
//   perapp volume PID LEVEL MUTE     sets an app's level in the Volume Mixer
//   perapp capture PID SECONDS FILE  records one app, as 32-bit float stereo 48 kHz
//   perapp relay PID SECONDS GAIN RAW HZ DB [HZ DB ...]   records it, amplifies, EQs, plays it
#define INITGUID
#include <windows.h>
#include <mmdeviceapi.h>
#include <audioclient.h>
#include <audiopolicy.h>
#include <avrt.h>
#include <cmath>
#include <cstdio>
#include <cstdlib>
#include <deque>
#include <vector>
#ifndef M_PI
#define M_PI 3.14159265358979323846
#endif

static const GUID cIID_IAudioClient  = {0x1CB9AD4C,0xDBFA,0x4c32,{0xB1,0x78,0xC2,0xF5,0x68,0xA7,0x03,0xB2}};
static const GUID cIID_IAudioClient2 = {0x726778CD,0xF60A,0x4eda,{0x82,0xDE,0xE4,0x76,0x10,0xCD,0x78,0xAA}};
static const GUID cIID_Render  = {0xF294ACFC,0x3146,0x4483,{0xA7,0xBF,0xAD,0xDC,0xA7,0xC2,0x60,0xE2}};
static const GUID cIID_Capture = {0xC8ADBD64,0xE71E,0x48a0,{0xA4,0xDE,0x18,0x5C,0x39,0x5C,0xD3,0x17}};
static const GUID cIID_Mgr2    = {0x77AA99A0,0x1BD6,0x484F,{0x8B,0xC7,0x2C,0x65,0x4C,0x9A,0x9B,0x6F}};
static const GUID cIID_Ctl2    = {0xbfb7ff88,0x7239,0x4fc9,{0x8f,0xa2,0x07,0xc9,0x50,0xbe,0x9c,0x6d}};
static const GUID cIID_Vol     = {0x87CE5498,0x68D6,0x44E5,{0x92,0x15,0x6D,0xA4,0x7E,0xF8,0x83,0xD8}};
static const GUID cIID_Handler = {0x41D949AB,0x9862,0x444A,{0x80,0xF6,0xC2,0x61,0x33,0x4D,0xA5,0xEB}};
static const GUID cIID_Agile   = {0x94ea2b94,0xe9cc,0x49e0,{0xc0,0xff,0xee,0x64,0xca,0x8f,0x5b,0x90}};
static const GUID cCLSID_Enum  = {0xBCDE0395,0xE52F,0x467C,{0x8E,0x3D,0xC4,0x57,0x92,0x91,0x69,0x2E}};
static const GUID cIID_Enum    = {0xA95664D2,0x9614,0x4F35,{0xA7,0x46,0xDE,0x8D,0xB6,0x36,0x17,0xE6}};

#define OK(x) do { HRESULT h_ = (x); if (FAILED(h_)) { printf("failed 0x%08lx: %s\n", (unsigned long)h_, #x); fflush(stdout); exit(2); } } while (0)

static WAVEFORMATEX fmt() {
  WAVEFORMATEX f = {}; f.wFormatTag = 3; f.nChannels = 2; f.nSamplesPerSec = 48000;
  f.wBitsPerSample = 32; f.nBlockAlign = 8; f.nAvgBytesPerSec = 384000; return f;
}
static IMMDevice *device() {
  IMMDeviceEnumerator *e; IMMDevice *d;
  OK(CoCreateInstance(cCLSID_Enum, 0, CLSCTX_ALL, cIID_Enum, (void **)&e));
  OK(e->GetDefaultAudioEndpoint(eRender, eConsole, &d)); return d;
}

struct Player {
  IAudioClient *c; IAudioRenderClient *r; HANDLE ev; UINT32 size;
  Player(bool raw, bool own = false) {
    OK(device()->Activate(cIID_IAudioClient, CLSCTX_ALL, 0, (void **)&c));
    if (raw) {
      IAudioClient2 *c2; OK(c->QueryInterface(cIID_IAudioClient2, (void **)&c2));
      struct { UINT32 cb; BOOL offload; int category; int options; } p = {16, FALSE, 0, 1 /*RAW*/};
      OK(c2->SetClientProperties((AudioClientProperties *)&p));
    }
    WAVEFORMATEX f = fmt();
    OK(c->Initialize(AUDCLNT_SHAREMODE_SHARED, 0x80000000 | 0x08000000 | 0x00040000 /*convert, event*/, 0, 0, &f, own ? &cIID_Handler /*any new id*/ : 0));
    ev = CreateEventW(0, 0, 0, 0); OK(c->SetEventHandle(ev)); OK(c->GetBufferSize(&size));
    OK(c->GetService(cIID_Render, (void **)&r));
  }
  template <class F> void fill(F next) { // tops the buffer up
    UINT32 pad; OK(c->GetCurrentPadding(&pad)); UINT32 n = size - pad; if (!n) return;
    BYTE *b; OK(r->GetBuffer(n, &b)); next((float *)b, n); OK(r->ReleaseBuffer(n, 0));
  }
};

struct Handler : IActivateAudioInterfaceCompletionHandler {
  HANDLE done = CreateEventW(0, 0, 0, 0);
  STDMETHODIMP QueryInterface(REFIID i, void **p) override {
    if (i == IID_IUnknown || i == cIID_Handler || i == cIID_Agile) { *p = this; return S_OK; }
    *p = 0; return E_NOINTERFACE;
  }
  STDMETHODIMP_(ULONG) AddRef() override { return 2; }
  STDMETHODIMP_(ULONG) Release() override { return 1; }
  STDMETHODIMP ActivateCompleted(IActivateAudioInterfaceAsyncOperation *) override { SetEvent(done); return S_OK; }
};

struct Recorder { // one app and its child processes
  IAudioClient *c = 0; IAudioCaptureClient *r; HANDLE ev;
  Recorder(DWORD pid) {
    typedef HRESULT(WINAPI * Fn)(LPCWSTR, REFIID, PROPVARIANT *, IActivateAudioInterfaceCompletionHandler *, IActivateAudioInterfaceAsyncOperation **);
    Fn activate = (Fn)(void *)GetProcAddress(LoadLibraryW(L"mmdevapi.dll"), "ActivateAudioInterfaceAsync");
    struct { int type; DWORD pid; int mode; } p = {1, pid, 0};
    PROPVARIANT v = {}; v.vt = VT_BLOB; v.blob.cbSize = sizeof p; v.blob.pBlobData = (BYTE *)&p;
    static Handler h; IActivateAudioInterfaceAsyncOperation *op;
    OK(activate(L"VAD\\Process_Loopback", cIID_IAudioClient, &v, &h, &op));
    if (WaitForSingleObject(h.done, 5000)) { puts("failed: activation timed out"); exit(2); }
    HRESULT hr; IUnknown *u; OK(op->GetActivateResult(&hr, &u)); OK(hr);
    OK(u->QueryInterface(cIID_IAudioClient, (void **)&c));
    WAVEFORMATEX f = fmt();
    OK(c->Initialize(AUDCLNT_SHAREMODE_SHARED, 0x00020000 | 0x00040000 | 0x80000000, 200000, 0, &f, 0));
    ev = CreateEventW(0, 0, 0, 0); OK(c->SetEventHandle(ev)); OK(c->GetService(cIID_Capture, (void **)&r)); OK(c->Start());
  }
  template <class F> void drain(F got) {
    UINT32 n;
    while (SUCCEEDED(r->GetNextPacketSize(&n)) && n) {
      BYTE *b; DWORD fl; OK(r->GetBuffer(&b, &n, &fl, 0, 0));
      std::vector<float> s((float *)b, (float *)b + n * 2); if (fl & 2) s.assign(n * 2, 0.f);
      OK(r->ReleaseBuffer(n)); got(s);
    }
  }
};

int main(int n, char **a) {
  if (n < 4) return 1;
  OK(CoInitializeEx(0, COINIT_MULTITHREADED));
  char m = a[1][0]; ULONGLONG t0 = GetTickCount64();
  DWORD task = 0; AvSetMmThreadCharacteristicsW(L"Pro Audio", &task);
  if (m == 't') {
    double hz = atof(a[2]), secs = atof(a[3]); Player p(n > 4 && a[4][0] == 'r'); long i = 0; OK(p.c->Start());
    while (GetTickCount64() - t0 < secs * 1000) {
      p.fill([&](float *b, UINT32 k) { for (UINT32 j = 0; j < k; j++, i++) {
        float x = hz ? (float)(0.1 * sin(2 * M_PI * hz * i / 48000)) : (i % 24000 < 24 ? 0.5f : 0.f); b[2 * j] = b[2 * j + 1] = x; } });
      WaitForSingleObject(p.ev, 100);
    }
  } else if (m == 'b') { // b HZ SECONDS: a tone, joined after 5 s by a second, louder stream of its own
    double hz = atof(a[2]), secs = atof(a[3]); Player p(false); long i = 0, k2 = 0; OK(p.c->Start()); Player *q = 0;
    while (GetTickCount64() - t0 < secs * 1000) {
      p.fill([&](float *b, UINT32 k) { for (UINT32 j = 0; j < k; j++, i++) b[2 * j] = b[2 * j + 1] = (float)(0.1 * sin(2 * M_PI * hz * i / 48000)); });
      if (!q && GetTickCount64() - t0 > 5000) { q = new Player(false, true); OK(q->c->Start()); }
      if (q) q->fill([&](float *b, UINT32 k) { for (UINT32 j = 0; j < k; j++, k2++) b[2 * j] = b[2 * j + 1] = (float)(0.2 * sin(2 * M_PI * 3 * hz * k2 / 48000)); });
      WaitForSingleObject(p.ev, 100);
    }
  } else if (m == 'v') {
    DWORD want = atoi(a[2]); IAudioSessionManager2 *g; IAudioSessionEnumerator *e; int k, hit = 0;
    OK(device()->Activate(cIID_Mgr2, CLSCTX_ALL, 0, (void **)&g)); OK(g->GetSessionEnumerator(&e)); OK(e->GetCount(&k));
    for (int i = 0; i < k; i++) {
      IAudioSessionControl *c; IAudioSessionControl2 *c2; ISimpleAudioVolume *v; DWORD id;
      OK(e->GetSession(i, &c)); OK(c->QueryInterface(cIID_Ctl2, (void **)&c2)); c2->GetProcessId(&id); if (id != want) continue;
      OK(c->QueryInterface(cIID_Vol, (void **)&v)); OK(v->SetMasterVolume((float)atof(a[3]), 0)); OK(v->SetMute(atoi(a[4]), 0)); hit++;
    }
    printf("sessions changed: %d\n", hit); return hit ? 0 : 3;
  } else if (m == 'c') {
    Recorder r(atoi(a[2])); FILE *f = fopen(a[4], "wb"); double secs = atof(a[3]);
    while (GetTickCount64() - t0 < secs * 1000) { WaitForSingleObject(r.ev, 100); r.drain([&](std::vector<float> &s) { fwrite(s.data(), 4, s.size(), f); }); }
    fclose(f);
  } else if (m == 'r') {
    double secs = atof(a[3]), gain = atof(a[4]), in = 0, out = 0;
    struct Peak { double b0, b1, b2, a2, z[2][2]; }; std::vector<Peak> eq;
    for (int i = 6; i + 1 < n; i += 2) { // Q 1, the same formula Equalizer APO uses
      double A = pow(10, atof(a[i + 1]) / 40), w = 2 * M_PI * atof(a[i]) / 48000, al = sin(w) / 2, a0 = 1 + al / A;
      eq.push_back({(1 + al * A) / a0, -2 * cos(w) / a0, (1 - al * A) / a0, (1 - al / A) / a0, {}});
    }
std::deque<float> q; long gaps = 0; size_t most = 0; bool going = false;
    Player p(atoi(a[5])); Recorder r(atoi(a[2]));
    p.fill([](float *b, UINT32 k) { ZeroMemory(b, k * 8); }); OK(p.c->Start());
    REFERENCE_TIME lat; p.c->GetStreamLatency(&lat); printf("buffer %u frames, stream latency %.1f ms\n", p.size, lat / 1e4);
    HANDLE both[2] = {r.ev, p.ev};
    while (GetTickCount64() - t0 < secs * 1000) {
      WaitForMultipleObjects(2, both, FALSE, 100);
      r.drain([&](std::vector<float> &s) { for (size_t i = 0; i < s.size(); i++) {
        double x = s[i] * gain; in = fmax(in, fabs(x));
        for (Peak &e : eq) { double *y = e.z[i & 1], o = e.b0 * x + y[0]; y[0] = e.b1 * x - e.b1 * o + y[1]; y[1] = e.b2 * x - e.a2 * o; x = o; }
        out = fmax(out, fabs(x)); q.push_back((float)x); } });
      p.fill([&](float *b, UINT32 k) {
        if (!going && q.size() >= 960) going = true;             // start with 10 ms in hand
        while (q.size() > 2 * (k + 960)) q.pop_front(), q.pop_front(); // never drift behind
        if (going && q.size() < 2 * k) gaps++;
        for (UINT32 i = 0; i < 2 * k; i++) { if (going && !q.empty()) { b[i] = q.front(); q.pop_front(); } else b[i] = 0; } });
      if (q.size() > most) most = q.size();
    }
    printf("gaps %ld, most waiting %.1f ms, peak in %.3f out %.3f\n", gaps, most / 96.0, in, out);
  }
  return 0;
}
