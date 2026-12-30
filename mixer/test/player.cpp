// Plays test sounds for test.py.
//   player tone HZ SECONDS    a tone (HZ 0: a click every half second)
//   player b HZ SECONDS       a tone, joined after 5 s by a second, louder one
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
static const GUID cIID_Handler = {0x41D949AB,0x9862,0x444A,{0x80,0xF6,0xC2,0x61,0x33,0x4D,0xA5,0xEB}};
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
  } else if (m == 'i') { // i HZ SECONDS: 0.3 s of tone every 2.3 s, like someone talking now and then
    double hz = atof(a[2]); Player p(false); long i = 0; OK(p.c->Start());
    while (GetTickCount64() - t0 < atof(a[3]) * 1000) {
      p.fill([&](float *b, UINT32 k) { for (UINT32 j = 0; j < k; j++, i++) b[2 * j] = b[2 * j + 1] = i % 110400 < 14400 ? (float)(0.1 * sin(2 * M_PI * hz * i / 48000)) : 0.f; });
      WaitForSingleObject(p.ev, 100);
    }
  } else if (m == 'n') { // n: opens a new, silent stream over and over, as notifications do
    while (GetTickCount64() - t0 < atof(a[3]) * 1000) { Player p(false, true); OK(p.c->Start()); Sleep(300); p.c->Stop(); p.r->Release(); p.c->Release(); }
  } else if (m == 'b') { // b HZ SECONDS: a tone, joined after 5 s by a second, louder stream of its own
    double hz = atof(a[2]), secs = atof(a[3]); Player p(false); long i = 0, k2 = 0; OK(p.c->Start()); Player *q = 0;
    while (GetTickCount64() - t0 < secs * 1000) {
      p.fill([&](float *b, UINT32 k) { for (UINT32 j = 0; j < k; j++, i++) b[2 * j] = b[2 * j + 1] = (float)(0.1 * sin(2 * M_PI * hz * i / 48000)); });
      if (!q && GetTickCount64() - t0 > 5000) { q = new Player(false, true); OK(q->c->Start()); }
      if (q) q->fill([&](float *b, UINT32 k) { for (UINT32 j = 0; j < k; j++, k2++) b[2 * j] = b[2 * j + 1] = (float)(0.2 * sin(2 * M_PI * 3 * hz * k2 / 48000)); });
      WaitForSingleObject(p.ev, 100);
    }
  }
  return 0;
}
