// Tonebench mixer: gives single programs their own volume and EQ, without a driver.
//
// Volume alone (up to 100%) is set on the program's sound, as the Volume Mixer does.
// For an own EQ, the program is turned down until it can't be heard, recorded with
// Windows' per-process recording, brought back up, processed and played again.
//
// Tonebench writes the settings to stdin. When stdin closes, for whatever reason,
// all programs get their volume back and this process ends. The volumes used here
// are separate from the ones people see and set in the Volume Mixer. Windows
// remembers them, so a program that closes gets its volume back as well.
//
//   begin / dev<TAB>ID<TAB>MODE / app<TAB>EXE<TAB>GAIN<TAB>OWN<TAB>CHAIN<TAB>UNDO<TAB>DYNAMICS / end
//   watch 1, watch 0     report the programs that have sound, as JSON lines
//
// CHAIN is: left gain, right gain, then b0 b1 b2 a1 a2 for each filter (48 kHz).
// UNDO takes back what Equalizer APO will do to the result. MODE says whether it is
// needed on a device: 0 no, 1 yes, 2 yes, but only behind another program's device.
// EXE can be * for all other programs that play on a device with mode 1.
#include <windows.h>
#include <audioclient.h>
#include <audiopolicy.h>
#include <avrt.h>
#include <mmdeviceapi.h>
#include <tlhelp32.h>

#include <locale.h>

#include <algorithm>
#include <array>
#include <atomic>
#include <cmath>
#include <cstdio>
#include <cstdlib>
#include <iostream>
#include <map>
#include <memory>
#include <mutex>
#include <set>
#include <sstream>
#include <string>
#include <thread>
#include <vector>

#include "../plugin/dynamics.h"

using std::string;
using std::vector;

static const GUID kAudioClient = {0x1CB9AD4C, 0xDBFA, 0x4c32, {0xB1, 0x78, 0xC2, 0xF5, 0x68, 0xA7, 0x03, 0xB2}};
static const GUID kRender = {0xF294ACFC, 0x3146, 0x4483, {0xA7, 0xBF, 0xAD, 0xDC, 0xA7, 0xC2, 0x60, 0xE2}};
static const GUID kCapture = {0xC8ADBD64, 0xE71E, 0x48a0, {0xA4, 0xDE, 0x18, 0x5C, 0x39, 0x5C, 0xD3, 0x17}};
static const GUID kManager2 = {0x77AA99A0, 0x1BD6, 0x484F, {0x8B, 0xC7, 0x2C, 0x65, 0x4C, 0x9A, 0x9B, 0x6F}};
static const GUID kControl2 = {0xbfb7ff88, 0x7239, 0x4fc9, {0x8f, 0xa2, 0x07, 0xc9, 0x50, 0xbe, 0x9c, 0x6d}};
static const GUID kControl = {0xF4B1A599, 0x7266, 0x4319, {0xA8, 0xCA, 0xE7, 0x0A, 0xCB, 0x11, 0xE8, 0xCD}};
static const GUID kChannels = {0x1C158861, 0xB533, 0x4B30, {0xB1, 0xCF, 0xE8, 0x53, 0xE5, 0x1C, 0x59, 0xB8}};
static const GUID kMeter = {0xC02216F6, 0x8C67, 0x4B5B, {0x9D, 0x00, 0xD0, 0x08, 0xE7, 0x3E, 0x00, 0x64}};
static const GUID kNotify = {0x641DD20B, 0x4D41, 0x49CC, {0xAB, 0xA3, 0x17, 0x4B, 0x94, 0x77, 0xBB, 0x08}};
static const GUID kHandler = {0x41D949AB, 0x9862, 0x444A, {0x80, 0xF6, 0xC2, 0x61, 0x33, 0x4D, 0xA5, 0xEB}};
static const GUID kAgile = {0x94ea2b94, 0xe9cc, 0x49e0, {0xc0, 0xff, 0xee, 0x64, 0xca, 0x8f, 0x5b, 0x90}};
static const GUID kEnumClass = {0xBCDE0395, 0xE52F, 0x467C, {0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E}};
static const GUID kEnum = {0xA95664D2, 0x9614, 0x4F35, {0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6}};
static const GUID kUnknown = {0, 0, 0, {0xC0, 0, 0, 0, 0, 0, 0, 0x46}};

struct Meter : IUnknown { virtual HRESULT STDMETHODCALLTYPE GetPeakValue(float *peak) = 0; }; // IAudioMeterInformation, missing in MinGW

template <class T> struct Ref { // owns one COM reference
  T *p = nullptr;
  Ref() {}
  Ref(const Ref &o) : p(o.p) { if (p) p->AddRef(); }
  Ref(Ref &&o) noexcept : p(o.p) { o.p = nullptr; }
  Ref &operator=(Ref o) { std::swap(p, o.p); return *this; }
  ~Ref() { if (p) p->Release(); }
  T *operator->() const { return p; }
  explicit operator bool() const { return p; }
  void **out() { *this = Ref(); return (void **)&p; }
};

static const int kRate = 48000;
static const float kCut = 0.0003f; // -70 dB: how far a program with its own EQ is turned down

static WAVEFORMATEX format() {
  WAVEFORMATEX f = {};
  f.wFormatTag = WAVE_FORMAT_IEEE_FLOAT; f.nChannels = 2; f.nSamplesPerSec = kRate;
  f.wBitsPerSample = 32; f.nBlockAlign = 8; f.nAvgBytesPerSec = kRate * 8;
  return f;
}

// ---------- sound processing ----------

struct Chain {
  float left = 1, right = 1;
  vector<std::array<double, 5>> filters;
  static Chain parse(const string &s) {
    Chain c; std::istringstream in(s); std::array<double, 5> f;
    in >> c.left >> c.right;
    while (in >> f[0] >> f[1] >> f[2] >> f[3] >> f[4]) c.filters.push_back(f);
    return c;
  }
};

struct Settings {
  string exe;
  float gain = 1;
  int own = 0; // 1: own EQ, 2: only louder
  string chain, undo, dyn;
  bool operator==(const Settings &o) const { return exe == o.exe && gain == o.gain && own == o.own && chain == o.chain && undo == o.undo && dyn == o.dyn; }
};

class Processor {
  struct Filter { std::array<double, 5> c; double z[2][2] = {}; };
  vector<Filter> f_;
  float gain_[2] = {1, 1}, loud_ = 1, target_ = 1;
  TbDynamics dyn_, guard_; // guard: a limiter, for programs made louder
  size_t before_ = 0; // filters in front of the compressor
 public:
  Processor(const Settings &s, bool undo) {
    Chain c = Chain::parse(s.chain), u = undo ? Chain::parse(s.undo) : Chain();
    for (auto &x : c.filters) f_.push_back({x});
    before_ = f_.size();
    for (auto &x : u.filters) f_.push_back({x});
    pre_[0] = c.left; pre_[1] = c.right;
    gain_[0] = u.left; gain_[1] = u.right; loud_ = target_ = s.gain;
    tb_init(&guard_, kRate); guard_.s.threshold = 0; guard_.s.ratio = 1; guard_.s.makeup_db = 0; guard_.s.ceiling_db = 0; tb_update(&guard_);
    tb_init(&dyn_, kRate);
    dyn_.s.enabled = 0;
    if (s.dyn.size() > 4) { dyn_.s.enabled = 1; tb_settings_from_text(&dyn_.s, s.dyn.c_str(), -1); }
    tb_update(&dyn_);
  }
  float pre_[2] = {1, 1};
  void take(const Processor &o) { // go on from where the last settings were
    loud_ = o.loud_; guard_.lim_gain = o.guard_.lim_gain; dyn_.gr_db = o.dyn_.gr_db; dyn_.lim_gain = o.dyn_.lim_gain;
    if (f_.size() == o.f_.size() && before_ == o.before_) for (size_t i = 0; i < f_.size(); i++) memcpy(f_[i].z, o.f_[i].z, sizeof f_[i].z);
  }
  void run(float *b, size_t frames, float boost) {
    vector<float> l(frames), r(frames);
    for (size_t i = 0; i < frames; i++) {
      l[i] = (float)filter(0, before_, 0, b[2 * i] * (double)boost * pre_[0]);
      r[i] = (float)filter(0, before_, 1, b[2 * i + 1] * (double)boost * pre_[1]);
    }
    tb_process(&dyn_, l.data(), r.data(), l.data(), r.data(), (int)frames);
    for (size_t i = 0; i < frames; i++) { loud_ += (target_ - loud_) * 0.002f; l[i] *= loud_; r[i] *= loud_; }
    tb_process(&guard_, l.data(), r.data(), l.data(), r.data(), (int)frames);
    for (size_t i = 0; i < frames; i++) {
      b[2 * i] = (float)filter(before_, f_.size(), 0, l[i]) * gain_[0];
      b[2 * i + 1] = (float)filter(before_, f_.size(), 1, r[i]) * gain_[1];
    }
  }
 private:
  double filter(size_t from, size_t to, int ch, double x) {
    if (!(fabs(x) < 1e6)) x = 0;
    for (size_t i = from; i < to; i++) {
      Filter &f = f_[i]; double *z = f.z[ch], y = f.c[0] * x + z[0];
      z[0] = f.c[1] * x - f.c[3] * y + z[1]; z[1] = f.c[2] * x - f.c[4] * y; x = y;
    }
    return x;
  }
};

// ---------- playing one program again ----------

struct Activated : IActivateAudioInterfaceCompletionHandler {
  LONG refs = 1; HANDLE done = CreateEventW(0, 0, 0, 0);
  virtual ~Activated() { CloseHandle(done); }
  STDMETHODIMP QueryInterface(REFIID i, void **p) override {
    if (i == kUnknown || i == kHandler || i == kAgile) { *p = this; AddRef(); return S_OK; }
    *p = 0; return E_NOINTERFACE;
  }
  STDMETHODIMP_(ULONG) AddRef() override { return InterlockedIncrement(&refs); }
  STDMETHODIMP_(ULONG) Release() override { LONG n = InterlockedDecrement(&refs); if (!n) delete this; return n; }
  STDMETHODIMP ActivateCompleted(IActivateAudioInterfaceAsyncOperation *) override { SetEvent(done); return S_OK; }
};

class Relay {
 public:
  DWORD pid; std::wstring device;
  std::atomic<bool> stop{false}, failed{false}, ready{false}; // ready: recording; the program can be turned down
  std::atomic<bool> open{false};                              // the program is turned down; may be heard
  std::atomic<ULONGLONG> quietUntil{0};
  std::atomic<float> hold{0};
  std::atomic<ULONGLONG> heard{GetTickCount64()}; // when the recording last had any sound
  std::atomic<long> gaps{0}, blocked{0};
  std::atomic<bool> isDeaf{false};
  const int mode; const std::wstring title;
  Relay(DWORD p, std::wstring d, int m, std::wstring name, const Settings &s) : pid(p), device(d), mode(m), title(name), next_(s), changed_(true), t_([this] { main(); }) {}
  ~Relay() { stop = true; t_.join(); }
  void set(const Settings &s) { std::lock_guard<std::mutex> l(m_); if (!(s == next_)) { next_ = s; changed_ = true; } }
  ULONGLONG deafSince = 0; // for the main thread
  void hush(int ms) { quietUntil = GetTickCount64() + ms; }

 private:
  std::mutex m_; Settings next_; bool changed_; std::thread t_;

  void main() {
    CoInitializeEx(0, COINIT_MULTITHREADED);
    HRESULT hr = work();
    if (FAILED(hr)) { fprintf(stderr, "relay %lu: 0x%08lx\n", pid, (unsigned long)hr); failed = true; }
    CoUninitialize();
  }

#define TRY(x) do { HRESULT h_ = (x); if (FAILED(h_)) return h_; } while (0)
  HRESULT record(Ref<IAudioClient> &c, Ref<IAudioCaptureClient> &r, HANDLE ev) {
    typedef HRESULT(WINAPI * Fn)(LPCWSTR, REFIID, PROPVARIANT *, IActivateAudioInterfaceCompletionHandler *, IActivateAudioInterfaceAsyncOperation **);
    static Fn activate = (Fn)(void *)GetProcAddress(LoadLibraryW(L"mmdevapi.dll"), "ActivateAudioInterfaceAsync");
    if (!activate) return E_NOTIMPL;
    struct { int type; DWORD pid; int mode; } p = {1 /*process loopback*/, pid, 0 /*with its children*/};
    PROPVARIANT v = {}; v.vt = VT_BLOB; v.blob.cbSize = sizeof p; v.blob.pBlobData = (BYTE *)&p;
    Ref<Activated> h; h.p = new Activated;
    Ref<IActivateAudioInterfaceAsyncOperation> op; Ref<IUnknown> u; HRESULT hr;
    TRY(activate(L"VAD\\Process_Loopback", kAudioClient, &v, h.p, (IActivateAudioInterfaceAsyncOperation **)op.out()));
    if (WaitForSingleObject(h->done, 5000)) return E_FAIL;
    TRY(op->GetActivateResult(&hr, (IUnknown **)u.out())); TRY(hr);
    TRY(u->QueryInterface(kAudioClient, c.out()));
    WAVEFORMATEX f = format();
    TRY(c->Initialize(AUDCLNT_SHAREMODE_SHARED, AUDCLNT_STREAMFLAGS_LOOPBACK | AUDCLNT_STREAMFLAGS_EVENTCALLBACK | AUDCLNT_STREAMFLAGS_AUTOCONVERTPCM, 200000, 0, &f, 0));
    TRY(c->SetEventHandle(ev)); return c->GetService(kCapture, r.out());
  }
  HRESULT play(Ref<IAudioClient> &c, Ref<IAudioRenderClient> &r) {
    Ref<IMMDeviceEnumerator> e; Ref<IMMDevice> d;
    TRY(CoCreateInstance(kEnumClass, 0, CLSCTX_ALL, kEnum, e.out()));
    TRY(e->GetDevice(device.c_str(), (IMMDevice **)d.out()));
    TRY(d->Activate(kAudioClient, CLSCTX_ALL, 0, c.out()));
    WAVEFORMATEX f = format();
    TRY(c->Initialize(AUDCLNT_SHAREMODE_SHARED, AUDCLNT_STREAMFLAGS_AUTOCONVERTPCM | AUDCLNT_STREAMFLAGS_SRC_DEFAULT_QUALITY, 600000, 0, &f, 0));
    Ref<IAudioSessionControl> name; // for the Volume Mixer in Windows
    if (SUCCEEDED(c->GetService(kControl, name.out()))) {
      name->SetDisplayName((title + L" (Tonebench)").c_str(), 0);
      // During calls Windows turns down everything but the call. That would hit the
      // call itself here, and other programs twice: they are turned down already.
      Ref<IAudioSessionControl2> c2; if (SUCCEEDED(name->QueryInterface(kControl2, c2.out()))) c2->SetDuckingPreference(TRUE);
    }
    return c->GetService(kRender, r.out());
  }

  HRESULT work() {
    struct Event { HANDLE h = CreateEventW(0, 0, 0, 0); ~Event() { CloseHandle(h); } } ev;
    Ref<IAudioClient> in, out; Ref<IAudioCaptureClient> cap; Ref<IAudioRenderClient> ren;
    TRY(record(in, cap, ev.h));
    TRY(play(out, ren));
    UINT32 size; TRY(out->GetBufferSize(&size));
    DWORD task = 0; HANDLE pro = AvSetMmThreadCharacteristicsW(L"Pro Audio", &task);
    TRY(in->Start());
    ready = true;

    // What waits in the playback buffer is the delay added here. Start low, and
    // keep more only on PCs where that isn't enough.
    static const int first = getenv("TB_MARGIN") ? atoi(getenv("TB_MARGIN")) : 144;
    static const bool deaf = getenv("TB_DEAF"); // for the tests: a program that can't be recorded
    static const bool stall = getenv("TB_STALL"); long seen = 0; // for the tests: a hiccup after 3 seconds
    UINT32 margin = first;
    std::unique_ptr<Processor> now, old;
    bool playing = false; float volume = 0; // fades in and out
    ULONGLONG last = 0, lastGap = 0; double level = 0; int packets = 0;
    vector<float> s, t, silence;
    auto write = [&](const float *x, UINT32 n) -> HRESULT {
      BYTE *b; UINT32 pad; TRY(out->GetCurrentPadding(&pad)); n = std::min(n, size - pad); if (!n) return S_OK;
      TRY(ren->GetBuffer(n, &b)); memcpy(b, x, n * 8); return ren->ReleaseBuffer(n, 0);
    };
    HRESULT hr = S_OK;
    while (!stop && SUCCEEDED(hr)) {
      WaitForSingleObject(ev.h, 50);
      UINT32 n;
      while (SUCCEEDED(hr = cap->GetNextPacketSize(&n)) && n) {
        BYTE *b; DWORD flags; if (FAILED(hr = cap->GetBuffer(&b, &n, &flags, 0, 0))) break;
        s.assign((float *)b, (float *)b + n * 2); if (flags & AUDCLNT_BUFFERFLAGS_SILENT) s.assign(n * 2, 0.f);
        cap->ReleaseBuffer(n);

        if (stall && ++seen == 300) Sleep(70);

        // Louder than a turned-down program can be: something of it isn't turned
        // down yet. Bringing that up would be a blast, so say nothing for a while.
        if (deaf) std::fill(s.begin(), s.end(), 0.f);
        float peak = 0; const float c = kCut; for (float x : s) peak = std::max(peak, fabsf(x));
        if (peak > 0) heard = GetTickCount64();
        if (open && peak > c * 1.5f) { hush(150); blocked++; }
        bool want = open && GetTickCount64() >= quietUntil;

        { std::lock_guard<std::mutex> l(m_); if (changed_) { old = std::move(now); now.reset(new Processor(next_, mode != 0)); if (old) now->take(*old); changed_ = false; } }
        if (!want && volume == 0) { std::fill(s.begin(), s.end(), 0.f); }
        else {
          if (peak > c * 1.5f) { std::fill(s.begin(), s.end(), 0.f); volume = 0; want = false; }
          t = s; now->run(s.data(), n, 1 / c);
          if (old) old->run(t.data(), n, 1 / c);
          for (UINT32 i = 0; i < n; i++) {
            if (old) for (int k = 0; k < 2; k++) s[2 * i + k] += (t[2 * i + k] - s[2 * i + k]) * (1 - (float)i / n);
            volume = want ? std::min(1.f, volume + 1.f / 960) : std::max(0.f, volume - 1.f / 240);
            for (int k = 0; k < 2; k++) s[2 * i + k] = std::max(-8.f, std::min(8.f, s[2 * i + k] * volume)); // above 1 only what Equalizer APO takes away again
          }
        }
        old.reset();

        UINT32 pad; if (FAILED(hr = out->GetCurrentPadding(&pad))) break;
        ULONGLONG ms = GetTickCount64();
        if (!playing || !pad) { // starting, or it ran dry
          if (playing && ms - last < 40) { gaps++; margin = std::min<UINT32>(margin + 96, 1440); lastGap = ms; }
          silence.assign(margin * 2, 0.f); write(silence.data(), margin);
          if (!playing) { if (FAILED(hr = out->Start())) break; playing = true; }
          level = 0; packets = 0;
        }
        last = ms;
        // Two devices never run at exactly the same speed. Once in a while leave out
        // two milliseconds, blended so that it can't be heard. After a hiccup much
        // more can be waiting; then leave out as much as there is in one go.
        level += pad; packets++;
        double extra = level / packets - margin;
        if (packets == 200 || (packets >= 25 && extra > 480)) {
          if (extra > 144 && n > 192) {
            UINT32 skip = extra > 480 ? n - 96 : 96; // frames
            for (UINT32 i = 0; i < 192; i++) s[i] += (s[2 * skip + i] - s[i]) * ((i / 2) / 96.f);
            s.erase(s.begin() + 192, s.begin() + 192 + 2 * skip); n -= skip;
          }
          hold = (float)(level / packets / 48); level = 0; packets = 0;
          if (ms - lastGap > 300000 && margin > (UINT32)first) { margin -= 48; lastGap = ms; }
        }
        if (FAILED(hr = write(s.data(), n))) break;
      }
    }
    if (playing) { Sleep(25); out->Stop(); }
    in->Stop();
    if (pro) AvRevertMmThreadCharacteristics(pro);
    return hr;
  }
};

// ---------- programs and their sound ----------

static string utf8(const wchar_t *w) {
  int n = WideCharToMultiByte(CP_UTF8, 0, w, -1, 0, 0, 0, 0); if (n < 2) return "";
  string s(n - 1, 0); WideCharToMultiByte(CP_UTF8, 0, w, -1, &s[0], n, 0, 0); return s;
}
static std::wstring wide(const string &s) { int n = MultiByteToWideChar(CP_UTF8, 0, s.c_str(), -1, 0, 0); std::wstring w(n, 0); MultiByteToWideChar(CP_UTF8, 0, s.c_str(), -1, &w[0], n); w.resize(n ? n - 1 : 0); return w; }
static string lower(string s) { for (char &c : s) if (c >= 'A' && c <= 'Z') c += 32; return s; }
static string quoted(const string &s) {
  string o = "\""; for (unsigned char c : s) { if (c == '"' || c == '\\') o += '\\'; if (c >= 32) o += (char)c; } return o + '"';
}

struct Program { string exe, name; DWORD root = 0; std::set<DWORD> above; }; // above: what started it

static string fileName(DWORD pid) {
  HANDLE h = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, 0, pid); if (!h) return "";
  wchar_t path[1024]; DWORD n = 1024; BOOL ok = QueryFullProcessImageNameW(h, 0, path, &n); CloseHandle(h); if (!ok) return "";
  wchar_t *name = wcsrchr(path, L'\\'); return utf8(name ? name + 1 : path);
}

static string described(DWORD pid) { // "Discord", from the file's properties
  HANDLE h = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, 0, pid); if (!h) return "";
  wchar_t path[1024]; DWORD n = 1024; BOOL ok = QueryFullProcessImageNameW(h, 0, path, &n); CloseHandle(h); if (!ok) return "";
  DWORD x, size = GetFileVersionInfoSizeW(path, &x); if (!size) return "";
  vector<BYTE> v(size); if (!GetFileVersionInfoW(path, 0, size, v.data())) return "";
  struct { WORD lang, page; } *t; UINT k; wchar_t key[80], *d;
  if (!VerQueryValueW(v.data(), L"\\VarFileInfo\\Translation", (void **)&t, &k) || k < 4) return "";
  swprintf(key, 80, L"\\StringFileInfo\\%04x%04x\\FileDescription", t->lang, t->page);
  return VerQueryValueW(v.data(), key, (void **)&d, &k) && k > 1 ? utf8(d) : "";
}

static std::map<DWORD, Program> g_programs;
static const Program &program(DWORD pid) {
  auto it = g_programs.find(pid);
  if (it != g_programs.end()) return it->second;
  std::map<DWORD, std::pair<string, DWORD>> all; // name and parent of every process
  HANDLE snap = CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS, 0);
  PROCESSENTRY32W e; e.dwSize = sizeof e;
  for (BOOL ok = Process32FirstW(snap, &e); ok; ok = Process32NextW(snap, &e)) all[e.th32ProcessID] = {utf8(e.szExeFile), e.th32ParentProcessID};
  CloseHandle(snap);
  Program p; p.exe = all[pid].first; p.root = pid;
  // Browsers, Discord and Spotify play sound from a helper process.
  for (int i = 0; i < 8; i++) { DWORD up = all[p.root].second; if (!up || !all.count(up) || lower(all[up].first) != lower(p.exe)) break; p.root = up; }
  for (DWORD up = all[p.root].second; up && all.count(up) && up != p.root && p.above.insert(up).second;) up = all[up].second;
  p.name = described(pid);
  if (p.name.empty()) p.name = p.exe.substr(0, p.exe.rfind('.'));
  return g_programs[pid] = p;
}

static HANDLE g_wake;
static std::mutex g_relays_lock;
static std::map<string, std::unique_ptr<Relay>> g_relays; // by key(): one for each running copy of a program

static string key(const Program &p) { return lower(p.exe) + "|" + std::to_string(p.root); }
static string exeOf(const string &key) { return key.substr(0, key.rfind('|')); }

struct NewSession : IAudioSessionNotification {
  STDMETHODIMP QueryInterface(REFIID i, void **p) override { if (i == kUnknown || i == kNotify) { *p = this; return S_OK; } *p = 0; return E_NOINTERFACE; }
  STDMETHODIMP_(ULONG) AddRef() override { return 2; }
  STDMETHODIMP_(ULONG) Release() override { return 1; }
  STDMETHODIMP OnSessionCreated(IAudioSessionControl *c) override { // not turned down yet
    Ref<IAudioSessionControl2> c2; DWORD pid = 0; if (SUCCEEDED(c->QueryInterface(kControl2, c2.out()))) c2->GetProcessId(&pid);
    string exe = pid ? lower(fileName(pid)) : "";
    { std::lock_guard<std::mutex> l(g_relays_lock); for (auto &r : g_relays) if (exe.empty() || exe == exeOf(r.first)) r.second->hush(120); }
    SetEvent(g_wake); return S_OK;
  }
} g_newSession;

struct Session { Ref<IAudioSessionControl> control; Ref<IChannelAudioVolume> volume; Program program; std::wstring device; bool playing; string id; DWORD pid; };

class Sessions {
  Ref<IMMDeviceEnumerator> enum_;
  std::map<std::wstring, Ref<IAudioSessionManager2>> managers_;
  ULONGLONG listed_ = 0;
  struct Held { Ref<IAudioSessionControl> control; Session s; };
  std::map<string, Held> held_; // sessions whose volume was changed
 public:
  void hold(const Session &s, const Ref<IAudioSessionControl> &c) { held_[s.id] = {c, s}; }
  void drop(const string &id) { held_.erase(id); }
  void returnClosed(); // gives closed programs their volume back

  vector<Session> list() {
    vector<Session> out;
    if (!enum_ && FAILED(CoCreateInstance(kEnumClass, 0, CLSCTX_ALL, kEnum, enum_.out()))) return out;
    if (GetTickCount64() - listed_ > 2000 || managers_.empty()) { listed_ = GetTickCount64(); devices(); }
    for (auto it = managers_.begin(); it != managers_.end();) {
      Ref<IAudioSessionEnumerator> e; int n = 0;
      if (FAILED(it->second->GetSessionEnumerator((IAudioSessionEnumerator **)e.out())) || FAILED(e->GetCount(&n))) { it = managers_.erase(it); continue; }
      for (int i = 0; i < n; i++) {
        Ref<IAudioSessionControl> c; Ref<IAudioSessionControl2> c2; Session s; DWORD pid; AudioSessionState st; wchar_t *id;
        if (FAILED(e->GetSession(i, (IAudioSessionControl **)c.out())) || FAILED(c->QueryInterface(kControl2, c2.out())) || FAILED(c->GetState(&st)) || st == AudioSessionStateExpired) continue;
        if (c2->IsSystemSoundsSession() == S_OK || FAILED(c2->GetProcessId(&pid)) || !pid || pid == GetCurrentProcessId()) continue;
        if (FAILED(c->QueryInterface(kChannels, s.volume.out()))) continue;
        if (FAILED(c2->GetSessionInstanceIdentifier(&id))) continue;
        s.id = utf8(id); CoTaskMemFree(id); s.control = c;
        s.program = program(pid); s.pid = pid; s.device = it->first; s.playing = st == AudioSessionStateActive;
        if (!s.program.exe.empty()) out.push_back(s);
      }
      ++it;
    }
    return out;
  }
 private:
  void devices() {
    Ref<IMMDeviceCollection> all; UINT n = 0; std::set<std::wstring> seen;
    if (FAILED(enum_->EnumAudioEndpoints(eRender, DEVICE_STATE_ACTIVE, (IMMDeviceCollection **)all.out())) || FAILED(all->GetCount(&n))) return;
    for (UINT i = 0; i < n; i++) {
      Ref<IMMDevice> d; wchar_t *id; if (FAILED(all->Item(i, (IMMDevice **)d.out())) || FAILED(d->GetId(&id))) continue;
      std::wstring key = id; CoTaskMemFree(id); seen.insert(key);
      if (managers_.count(key)) continue;
      Ref<IAudioSessionManager2> m; if (FAILED(d->Activate(kManager2, CLSCTX_ALL, 0, m.out()))) continue;
      m->RegisterSessionNotification(&g_newSession); managers_[key] = m;
    }
    for (auto it = managers_.begin(); it != managers_.end();) if (seen.count(it->first)) ++it; else it = managers_.erase(it);
  }
};

static float volumeOf(const Session &s) { float v = 1; UINT32 n = 0; if (SUCCEEDED(s.volume->GetChannelCount(&n)) && n) s.volume->GetChannelVolume(0, &v); return v; }
static bool setVolume(const Session &s, float v) {
  UINT32 n = 0; bool ok = SUCCEEDED(s.volume->GetChannelCount(&n)) && n;
  for (UINT32 i = 0; i < n; i++) { float was; if (FAILED(s.volume->GetChannelVolume(i, &was)) || (fabsf(was - v) > v * 1e-3f && FAILED(s.volume->SetChannelVolume(i, v, 0)))) ok = false; }
  return ok;
}

void Sessions::returnClosed() {
  for (auto it = held_.begin(); it != held_.end();) {
    AudioSessionState st;
    if (FAILED(it->second.control->GetState(&st)) || st == AudioSessionStateExpired) { setVolume(it->second.s, 1); it = held_.erase(it); } else ++it;
  }
}

// ---------- main ----------

static std::mutex g_lock;
static std::map<string, Settings> g_settings;
static std::map<string, int> g_devices;
static bool g_watch = false, g_quit = false;

static void readSettings() {
  std::map<string, Settings> next; std::map<string, int> devs; string line;
  while (std::getline(std::cin, line)) {
    while (!line.empty() && (line.back() == '\n' || line.back() == '\r')) line.pop_back();
    if (line == "begin") next.clear(), devs.clear();
    else if (line == "end") { std::lock_guard<std::mutex> l(g_lock); g_settings = next; g_devices = devs; }
    else if (line.rfind("watch ", 0) == 0) { std::lock_guard<std::mutex> l(g_lock); g_watch = line[6] == '1'; }
    else if (line.rfind("dev\t", 0) == 0) { size_t t = line.rfind('\t'); devs[lower(line.substr(4, t - 4))] = atoi(line.c_str() + t); }
    else if (line.rfind("app\t", 0) == 0) {
      vector<string> p; std::istringstream in(line); string x; while (std::getline(in, x, '\t')) p.push_back(x);
      if (p.size() < 7) continue;
      Settings s; s.exe = lower(p[1]); s.gain = std::max(0.f, std::min(4.f, (float)atof(p[2].c_str())));
      s.own = atoi(p[3].c_str()); s.chain = p[4]; s.undo = p[5]; s.dyn = p[6]; next[s.exe] = s;
    }
    SetEvent(g_wake);
  }
  std::lock_guard<std::mutex> l(g_lock); g_quit = true; SetEvent(g_wake);
}

// Signing out or shutting down: a moment to put the volumes back.
static BOOL WINAPI ending(DWORD) {
  { std::lock_guard<std::mutex> l(g_lock); g_quit = true; } SetEvent(g_wake); Sleep(3000); return TRUE;
}

static int modeOf(const std::map<string, int> &devs, const std::wstring &id) {
  string k = lower(utf8(id.c_str())); size_t dot = k.rfind('.'); auto i = devs.find(k.substr(dot == string::npos ? 0 : dot + 1));
  return i == devs.end() ? 0 : i->second;
}

int main() {
  setlocale(LC_NUMERIC, "C");
  CoInitializeEx(0, COINIT_MULTITHREADED);
  g_wake = CreateEventW(0, 0, 0, 0);
  SetConsoleCtrlHandler(ending, TRUE);
  std::thread(readSettings).detach();
  // Two of these would undo each other's volumes. During an update the old one may
  // still be finishing.
  HANDLE only = CreateMutexW(0, FALSE, L"Local\\TonebenchMixer");
  for (DWORD r; (r = WaitForSingleObject(only, 200)) != WAIT_OBJECT_0 && r != WAIT_ABANDONED;) { std::lock_guard<std::mutex> l(g_lock); if (g_quit) ExitProcess(0); }
  Sessions sessions; string said; std::map<string, ULONGLONG> retryAt, readyAt; std::set<string> touched;
  for (;;) {
    std::map<string, Settings> want; std::map<string, int> devs; bool quit, watch;
    { std::lock_guard<std::mutex> l(g_lock); quit = g_quit; watch = g_watch; devs = g_devices; if (!quit) want = g_settings; }
    ULONGLONG ms = GetTickCount64(); bool soon = false;
    vector<Session> all = sessions.list();
    std::set<DWORD> alive; for (auto &s : all) alive.insert(s.pid);
    for (auto it = g_programs.begin(); it != g_programs.end();) if (alive.count(it->first)) ++it; else it = g_programs.erase(it); // Windows gives the numbers out again

    // What a program should sound like. Recording one also records what it started, so
    // * leaves out a launcher while its game has sound.
    std::set<DWORD> starters; for (auto &s : all) starters.insert(s.program.above.begin(), s.program.above.end());
    auto wanted = [&](const Session &s) {
      auto w = want.find(lower(s.program.exe));
      if (w == want.end() && modeOf(devs, s.device) == 1 && !starters.count(s.program.root)) w = want.find("*");
      return w;
    };

    // 1. Programs that need their own EQ, and where they play.
    std::map<string, std::pair<DWORD, std::wstring>> need;
    std::map<string, string> names; std::map<string, Settings> as;
    for (int pass = 0; pass < 3; pass++) for (auto &s : all) { // where it already is, if it still plays there; then playing ones
      auto w = wanted(s); string k = key(s.program);
      if (w != want.end() && w->second.own && w->second.gain > 0 && (s.playing || (pass == 2 && (w->first != "*" || g_relays.count(k)))) && !need.count(k)) {
        if (!pass) { std::lock_guard<std::mutex> l(g_relays_lock); auto r = g_relays.find(k); if (r == g_relays.end() || r->second->device != s.device) continue; }
        need[k] = {s.program.root, s.device}; names[k] = s.program.name; as[k] = w->second;
      }
    }
    vector<std::unique_ptr<Relay>> ending;
    {
      std::lock_guard<std::mutex> l(g_relays_lock);
      for (auto it = g_relays.begin(); it != g_relays.end();) {
        auto n = need.find(it->first); Relay &r = *it->second;
        if (r.failed) retryAt[it->first] = ms + (r.isDeaf ? 60000 : 3000);
        if (n == need.end() || r.failed || r.pid != n->second.first || r.device != n->second.second || r.mode != (as[it->first].own == 2 ? 0 : modeOf(devs, n->second.second))) {
          r.open = false; readyAt.erase(it->first); ending.push_back(std::move(it->second)); it = g_relays.erase(it);
        } else ++it;
      }
    }
    for (auto &r : ending) r->stop = true;
    ending.clear(); // waits for them to fade out, before their programs come back
    for (auto &n : need) {
      std::lock_guard<std::mutex> l(g_relays_lock);
      auto &r = g_relays[n.first];
      if (r) r->set(as[n.first]);
      else if (ms >= retryAt[n.first]) { r.reset(new Relay(n.second.first, n.second.second, as[n.first].own == 2 ? 0 : modeOf(devs, n.second.second), wide(names[n.first]), as[n.first])); soon = true; }
      if (!r) g_relays.erase(n.first);
    }

    // 2. Everyone's volume.
    sessions.returnClosed();
    std::set<string> down, loudNow;
    for (auto &s : all) {
      string e = lower(s.program.exe), k = key(s.program); auto w = wanted(s); float v = 1; Relay *r = nullptr;
      { std::lock_guard<std::mutex> l(g_relays_lock); auto i = g_relays.find(k); if (i != g_relays.end()) r = i->second.get(); }
      if (w != want.end()) {
        v = std::min(1.f, w->second.gain);
        if (r && r->ready) { v = kCut; down.insert(k);
          // It plays, but nothing of it arrives: protected sound, for example. Then it
          // is better to hear it without an own EQ than not at all. After a pause the
          // recording is a little behind, so it has to stay that way for a while.
          Ref<Meter> meter; float p = 0; long long now = GetTickCount64(), quiet = now - (long long)r->heard;
          bool deaf = r->open && s.playing && quiet > 300 && SUCCEEDED(s.control->QueryInterface(kMeter, meter.out())) && SUCCEEDED(meter->GetPeakValue(&p)) && p > 1e-7f;
          if (deaf) loudNow.insert(k);
        }
        touched.insert(e);
      } else if (!touched.count(e)) {
        float is = volumeOf(s); if (is <= 0 || is > kCut * 1.01f) continue; // not ours; but a value this low is what a crash leaves behind
      }
      if (!setVolume(s, v)) down.erase(k);
      if (v == 1) sessions.drop(s.id); else sessions.hold(s, s.control);
    }
    {
      std::lock_guard<std::mutex> l(g_relays_lock);
      for (auto &r : g_relays) {
        if (!down.count(r.first)) { soon = true; continue; }
        if (!loudNow.count(r.first)) r.second->deafSince = 0;
        else if (!r.second->deafSince) r.second->deafSince = ms;
        else if (ms - r.second->deafSince > 2000) { fprintf(stderr, "%s can't be recorded\n", r.first.c_str()); r.second->isDeaf = true; r.second->failed = true; }
        if (!readyAt[r.first]) readyAt[r.first] = ms;
        if (ms - readyAt[r.first] > 60) r.second->open = true; else soon = true; // let the louder part pass by
      }
    }
    if (quit) break;

    // 3. Tell the window.
    if (watch) {
      std::map<string, std::pair<const Session *, bool>> apps;
      for (auto &s : all) { auto &a = apps[lower(s.program.exe)]; if (!a.first) a.first = &s; a.second |= s.playing; }
      string o = "{\"apps\":["; bool firstOne = true;
      for (auto &a : apps) {
        std::lock_guard<std::mutex> l(g_relays_lock); auto r = g_relays.find(key(a.second.first->program)); bool on = r != g_relays.end() && r->second->open; char more[160];
        snprintf(more, sizeof more, ",\"playing\":%s,\"own\":%s,\"hold\":%d,\"gaps\":%ld,\"blocked\":%ld,\"failed\":%s}", a.second.second ? "true" : "false", on ? "true" : "false",
                 on ? (int)(r->second->hold + .5f) : 0, on ? (long)r->second->gaps : 0, on ? (long)r->second->blocked : 0, ms < retryAt[key(a.second.first->program)] ? "true" : "false");
        o += string(firstOne ? "" : ",") + "{\"exe\":" + quoted(a.second.first->program.exe) + ",\"name\":" + quoted(a.second.first->program.name) + more; firstOne = false;
      }
      o += "]}"; if (o != said) { said = o; puts(o.c_str()); fflush(stdout); }
    } else said.clear();
    WaitForSingleObject(g_wake, soon ? 15 : want.empty() && !watch ? 2000 : 400);
  }
  ExitProcess(0);
}
