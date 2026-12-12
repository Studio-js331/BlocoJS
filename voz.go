// Voz: ler o texto em voz alta e salvar em áudio (MP3, WAV ou OGG),
// usando as vozes SAPI instaladas no Windows.
//
// Este arquivo foi feito para ser o mais independente possível, para poder
// ser levado para outro programa depois. Ele só depende de:
//   - settings com os campos VoiceName, VoiceRate, VoicePitch e VoiceVolume
//     (e do método save), guardados no config.json;
//   - da função newLabel(parent, texto) do main.go.
//
// Ordem do Tab na janela Voz (do jeito que o Juliano pediu):
//  1. campo de texto (escrever ou colar), já preenchido com a nota;
//  2. lista com todas as vozes instaladas no Windows;
//  3. velocidade (-10 a 10, normal é 0);
//  4. tonalidade (-10 a 10, normal é 0);
//  5. volume (0 a 100);
//  6. botões Falar, Pausar/Continuar, Parar, Salvar áudio e Fechar.
//
// A tonalidade usa a marca <pitch absmiddle="..."> do SAPI (não existe
// ajuste de tonalidade direto na interface ISpVoice). Algumas vozes
// podem ignorar esse ajuste; nesse caso a voz fala na tonalidade normal.
//
// Para salvar MP3/OGG, o programa grava primeiro um WAV temporário com a
// própria voz do Windows e depois converte com o ffmpeg embutido, que é
// extraído na primeira vez para %LOCALAPPDATA%\BlocoJS\ferramentas.
package main

import (
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/lxn/walk"
	"github.com/lxn/win"
)

//go:embed tools/ffmpeg.exe.gz
var vozFFmpegGz []byte

const vozFFmpegVersion = "1.0"

// ---------- COM (SAPI) ----------

type vozGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	// IID_ISpVoice
	vozIIDSpVoice = vozGUID{0x6C44DF74, 0x72B9, 0x4992, [8]byte{0xA1, 0xEC, 0xEF, 0x99, 0x6E, 0x04, 0x22, 0xD4}}
	// IID_ISpObjectTokenCategory
	vozIIDTokenCategory = vozGUID{0x2D3D3845, 0x39AF, 0x4850, [8]byte{0xBB, 0xF9, 0x40, 0xB4, 0x97, 0x80, 0x01, 0x1D}}
	// IID_ISpStream
	vozIIDSpStream = vozGUID{0x12E3CCA9, 0x7518, 0x44C5, [8]byte{0xA5, 0xE7, 0xBA, 0x5A, 0x79, 0xCB, 0x92, 0x9E}}
	// SPDFID_WaveFormatEx
	vozWaveFormatID = vozGUID{0xC31ADBAE, 0x527F, 0x4FF5, [8]byte{0xA2, 0x30, 0xF6, 0x2B, 0xB6, 0x1F, 0xF7, 0x0C}}
)

// Índices na vtable de cada interface (contados a partir das definições
// oficiais do SAPI: IUnknown + interfaces herdadas + métodos próprios).
const (
	vozIdxRelease = 2 // IUnknown::Release

	// ISpVoice (herda ISpEventSource -> ISpNotifySource -> IUnknown)
	vozIdxSetOutput = 13
	vozIdxPause     = 16
	vozIdxResume    = 17
	vozIdxSetVoice  = 18
	vozIdxGetVoice  = 19
	vozIdxSpeak     = 20
	vozIdxSetRate   = 28
	vozIdxSetVolume = 30
	vozIdxWaitDone  = 32
	// ISpDataKey
	vozIdxGetStringValue = 6
	vozIdxOpenKey        = 9
	// ISpObjectToken (herda ISpDataKey, que tem 15 métodos no total)
	vozIdxTokenGetID = 16
	// ISpObjectTokenCategory (herda ISpDataKey)
	vozIdxCategorySetID      = 15
	vozIdxCategoryEnumTokens = 18
	// IEnumSpObjectTokens
	vozIdxEnumNext = 3
	// ISpStream (herda ISpStreamFormat -> IStream)
	vozIdxStreamBindToFile = 17
	vozIdxStreamClose      = 18
)

const (
	vozSPFAsync         = 1
	vozSPFPurge         = 2
	vozSPFIsXML         = 8
	vozSPFMCreateAlways = 3
)

func vozComCall(obj unsafe.Pointer, index int, args ...uintptr) uintptr {
	vtable := *(*unsafe.Pointer)(obj)
	fn := *(*uintptr)(unsafe.Add(vtable, uintptr(index)*unsafe.Sizeof(uintptr(0))))
	all := append([]uintptr{uintptr(obj)}, args...)
	ret, _, _ := syscall.SyscallN(fn, all...)
	return ret
}

func vozHRFailed(hr uintptr) bool { return int32(hr) < 0 }

var (
	vozOle32        = syscall.NewLazyDLL("ole32.dll")
	vozCoInitialize = vozOle32.NewProc("CoInitializeEx")
	vozCoCreate     = vozOle32.NewProc("CoCreateInstance")
	vozCLSIDFromID  = vozOle32.NewProc("CLSIDFromProgID")
	vozCoTaskFree   = vozOle32.NewProc("CoTaskMemFree")
)

// vozCreateInstance cria um objeto COM pelo nome (ProgID), sem precisar
// decorar o CLSID de cada classe do SAPI.
func vozCreateInstance(progID string, iid *vozGUID) (unsafe.Pointer, error) {
	p, err := syscall.UTF16PtrFromString(progID)
	if err != nil {
		return nil, err
	}
	var clsid vozGUID
	hr, _, _ := vozCLSIDFromID.Call(uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&clsid)))
	if vozHRFailed(hr) {
		return nil, fmt.Errorf("CLSIDFromProgID %s: 0x%x", progID, uint32(hr))
	}
	var obj unsafe.Pointer
	hr, _, _ = vozCoCreate.Call(
		uintptr(unsafe.Pointer(&clsid)), 0, 1, // CLSCTX_INPROC_SERVER
		uintptr(unsafe.Pointer(iid)),
		uintptr(unsafe.Pointer(&obj)))
	if vozHRFailed(hr) || obj == nil {
		return nil, fmt.Errorf("CoCreateInstance %s: 0x%x", progID, uint32(hr))
	}
	return obj, nil
}

// vozReadCoString lê uma string devolvida pelo COM (LPWSTR) e libera a memória.
func vozReadCoString(p unsafe.Pointer) string {
	if p == nil {
		return ""
	}
	defer vozCoTaskFree.Call(uintptr(p))
	var buf []uint16
	for i := 0; ; i++ {
		c := *(*uint16)(unsafe.Add(p, uintptr(i)*2))
		if c == 0 {
			break
		}
		buf = append(buf, c)
		if i > 4096 {
			break
		}
	}
	return syscall.UTF16ToString(buf)
}

func vozUTF16(s string) uintptr {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		return 0
	}
	return uintptr(unsafe.Pointer(p))
}

// ---------- Motor de voz (uma thread só, dona dos objetos COM) ----------

type vozInfo struct {
	Name  string
	ID    string
	token unsafe.Pointer
}

type vozEngine struct {
	cmds chan func(*vozState)
}

type vozState struct {
	voice      unsafe.Pointer
	voices     []vozInfo
	defaultIdx int
	err        error

	speaking  bool
	paused    bool
	startedAt time.Time
	onStatus  func(string) // chamado da thread do motor; quem recebe sincroniza
}

var (
	vozEngineOnce sync.Once
	vozEngineInst *vozEngine
)

func vozGetEngine() *vozEngine {
	vozEngineOnce.Do(func() {
		e := &vozEngine{cmds: make(chan func(*vozState), 32)}
		go e.loop()
		vozEngineInst = e
	})
	return vozEngineInst
}

func (e *vozEngine) loop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	vozCoInitialize.Call(0, 2) // COINIT_APARTMENTTHREADED

	st := &vozState{defaultIdx: -1}
	st.init()

	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case fn := <-e.cmds:
			fn(st)
		case <-ticker.C:
			st.pollFinished()
		}
	}
}

// do manda um comando para a thread do motor e espera ele terminar.
func (e *vozEngine) do(fn func(*vozState)) {
	done := make(chan struct{})
	e.cmds <- func(st *vozState) {
		fn(st)
		close(done)
	}
	<-done
}

func (st *vozState) init() {
	voice, err := vozCreateInstance("SAPI.SpVoice", &vozIIDSpVoice)
	if err != nil {
		st.err = err
		return
	}
	st.voice = voice
	st.enumerateVoices()
}

// enumerateVoices lista todas as vozes SAPI instaladas (categoria Voices,
// que inclui as vozes clássicas e as vozes novas do Windows).
func (st *vozState) enumerateVoices() {
	category, err := vozCreateInstance("SAPI.SpObjectTokenCategory", &vozIIDTokenCategory)
	if err != nil {
		return
	}
	defer vozComCall(category, vozIdxRelease)

	hr := vozComCall(category, vozIdxCategorySetID,
		vozUTF16(`HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Speech\Voices`), 0)
	if vozHRFailed(hr) {
		return
	}
	var enum unsafe.Pointer
	hr = vozComCall(category, vozIdxCategoryEnumTokens, 0, 0,
		uintptr(unsafe.Pointer(&enum)))
	if vozHRFailed(hr) || enum == nil {
		return
	}
	defer vozComCall(enum, vozIdxRelease)

	for {
		var token unsafe.Pointer
		var fetched uint32
		hr = vozComCall(enum, vozIdxEnumNext, 1,
			uintptr(unsafe.Pointer(&token)),
			uintptr(unsafe.Pointer(&fetched)))
		if vozHRFailed(hr) || fetched == 0 || token == nil {
			break
		}
		info := vozInfo{token: token}
		var idPtr unsafe.Pointer
		if !vozHRFailed(vozComCall(token, vozIdxTokenGetID,
			uintptr(unsafe.Pointer(&idPtr)))) {
			info.ID = vozReadCoString(idPtr)
		}
		info.Name = vozTokenName(token, info.ID)
		st.voices = append(st.voices, info)
	}

	// Descobre qual é a voz padrão atual do Windows.
	var defToken unsafe.Pointer
	if !vozHRFailed(vozComCall(st.voice, vozIdxGetVoice,
		uintptr(unsafe.Pointer(&defToken)))) && defToken != nil {
		var idPtr unsafe.Pointer
		defID := ""
		if !vozHRFailed(vozComCall(defToken, vozIdxTokenGetID,
			uintptr(unsafe.Pointer(&idPtr)))) {
			defID = vozReadCoString(idPtr)
		}
		vozComCall(defToken, vozIdxRelease)
		for i, v := range st.voices {
			if defID != "" && strings.EqualFold(v.ID, defID) {
				st.defaultIdx = i
				break
			}
		}
	}
	if st.defaultIdx < 0 && len(st.voices) > 0 {
		st.defaultIdx = 0
	}
}

// vozTokenName pega o nome amigável da voz ("Microsoft Maria Desktop...").
func vozTokenName(token unsafe.Pointer, id string) string {
	var namePtr unsafe.Pointer
	// O valor padrão do token é a descrição da voz.
	if !vozHRFailed(vozComCall(token, vozIdxGetStringValue, 0,
		uintptr(unsafe.Pointer(&namePtr)))) {
		if name := strings.TrimSpace(vozReadCoString(namePtr)); name != "" {
			return name
		}
	}
	// Reserva: Attributes\Name.
	var attrs unsafe.Pointer
	if !vozHRFailed(vozComCall(token, vozIdxOpenKey, vozUTF16("Attributes"),
		uintptr(unsafe.Pointer(&attrs)))) && attrs != nil {
		defer vozComCall(attrs, vozIdxRelease)
		namePtr = nil
		if !vozHRFailed(vozComCall(attrs, vozIdxGetStringValue, vozUTF16("Name"),
			uintptr(unsafe.Pointer(&namePtr)))) {
			if name := strings.TrimSpace(vozReadCoString(namePtr)); name != "" {
				return name
			}
		}
	}
	// Última reserva: o fim do caminho do token.
	if idx := strings.LastIndex(id, `\`); idx >= 0 && idx+1 < len(id) {
		return id[idx+1:]
	}
	return "Voz sem nome"
}

func (st *vozState) notify(status string) {
	if st.onStatus != nil {
		st.onStatus(status)
	}
}

func (st *vozState) pollFinished() {
	if !st.speaking || st.paused || st.voice == nil {
		return
	}
	if time.Since(st.startedAt) < 500*time.Millisecond {
		return
	}
	// WaitUntilDone(0): S_OK (0) = terminou; S_FALSE (1) = ainda falando.
	if vozComCall(st.voice, vozIdxWaitDone, 0) == 0 {
		st.speaking = false
		st.notify("Terminou de falar")
	}
}

// applySettings ajusta voz, velocidade e volume antes de falar/salvar.
func (st *vozState) applySettings(voiceIdx, rate, volume int) {
	if st.voice == nil {
		return
	}
	if voiceIdx >= 0 && voiceIdx < len(st.voices) {
		vozComCall(st.voice, vozIdxSetVoice, uintptr(st.voices[voiceIdx].token))
	}
	vozComCall(st.voice, vozIdxSetRate, uintptr(int64(rate)))
	vozComCall(st.voice, vozIdxSetVolume, uintptr(volume))
}

func (st *vozState) stopLocked() {
	if st.voice == nil {
		return
	}
	if st.paused {
		vozComCall(st.voice, vozIdxResume)
		st.paused = false
	}
	// Falar um texto vazio com PURGE limpa a fila e para na hora.
	vozComCall(st.voice, vozIdxSpeak, vozUTF16(""), vozSPFAsync|vozSPFPurge, 0)
	st.speaking = false
}

// speakChunks enfileira os pedaços do texto para falar sem travar a janela.
func (st *vozState) speakChunks(chunks []string, pitch int) error {
	if st.voice == nil {
		return fmt.Errorf("nenhuma voz disponível neste computador")
	}
	st.stopLocked()
	for i, chunk := range chunks {
		flags := uintptr(vozSPFAsync | vozSPFIsXML)
		if i == 0 {
			flags |= vozSPFPurge
		}
		hr := vozComCall(st.voice, vozIdxSpeak,
			vozUTF16(vozPitchXML(chunk, pitch)), flags, 0)
		if vozHRFailed(hr) {
			return fmt.Errorf("a voz não conseguiu falar (erro 0x%x)", uint32(hr))
		}
	}
	st.speaking = true
	st.paused = false
	st.startedAt = time.Now()
	return nil
}

// saveWAV grava o texto num arquivo WAV usando a própria voz do Windows.
// Roda na thread do motor; progress recebe a porcentagem (0-100) e
// cancelled diz se o usuário pediu para cancelar.
func (st *vozState) saveWAV(path string, chunks []string, pitch int,
	progress func(int), cancelled func() bool) error {
	if st.voice == nil {
		return fmt.Errorf("nenhuma voz disponível neste computador")
	}
	st.stopLocked()

	stream, err := vozCreateInstance("SAPI.SpStream", &vozIIDSpStream)
	if err != nil {
		return err
	}
	defer vozComCall(stream, vozIdxRelease)

	// Formato do WAV: 22.050 Hz, 16 bits, mono (formato comum das vozes).
	waveFmt := vozWaveFormat{FormatTag: 1, Channels: 1, SamplesPerSec: 22050,
		AvgBytesPerSec: 44100, BlockAlign: 2, BitsPerSample: 16}
	hr := vozComCall(stream, vozIdxStreamBindToFile, vozUTF16(path),
		vozSPFMCreateAlways,
		uintptr(unsafe.Pointer(&vozWaveFormatID)),
		uintptr(unsafe.Pointer(&waveFmt)), 0)
	if vozHRFailed(hr) {
		return fmt.Errorf("não foi possível criar o arquivo de áudio (erro 0x%x)", uint32(hr))
	}
	// Manda a voz falar para o arquivo sem trocar o formato combinado:
	// se a voz usa outra taxa, o SAPI converte para 22.050 Hz sozinho.
	hr = vozComCall(st.voice, vozIdxSetOutput, uintptr(stream), 0)
	if vozHRFailed(hr) {
		vozComCall(stream, vozIdxStreamClose)
		return fmt.Errorf("não foi possível direcionar a voz para o arquivo (erro 0x%x)", uint32(hr))
	}

	var saveErr error
	for i, chunk := range chunks {
		if cancelled != nil && cancelled() {
			saveErr = errVozCancelled
			break
		}
		// Sem SPF_ASYNC: espera cada pedaço terminar de gravar.
		hr = vozComCall(st.voice, vozIdxSpeak,
			vozUTF16(vozPitchXML(chunk, pitch)), vozSPFIsXML, 0)
		if vozHRFailed(hr) {
			saveErr = fmt.Errorf("erro ao gravar a voz (0x%x)", uint32(hr))
			break
		}
		if progress != nil {
			progress((i + 1) * 100 / len(chunks))
		}
	}

	// Volta a saída para os alto-falantes e fecha o arquivo.
	vozComCall(st.voice, vozIdxSetOutput, 0, 1)
	vozComCall(stream, vozIdxStreamClose)
	return saveErr
}

type vozWaveFormat struct {
	FormatTag      uint16
	Channels       uint16
	SamplesPerSec  uint32
	AvgBytesPerSec uint32
	BlockAlign     uint16
	BitsPerSample  uint16
	ExtraSize      uint16
}

var errVozCancelled = fmt.Errorf("cancelado")

// ---------- Texto: pedaços e tonalidade ----------

// vozSplitText quebra textos longos em pedaços seguros para a voz,
// cortando de preferência no fim das frases.
func vozSplitText(text string, maxRunes int) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	var chunks []string
	var cur strings.Builder
	curLen := 0
	flush := func() {
		if strings.TrimSpace(cur.String()) != "" {
			chunks = append(chunks, cur.String())
		}
		cur.Reset()
		curLen = 0
	}
	for _, para := range strings.Split(text, "\n") {
		for _, sentence := range vozSplitSentences(para) {
			s := sentence
			for len([]rune(s)) > maxRunes {
				// Frase gigante sem pontuação: corta num espaço.
				runes := []rune(s)
				cut := maxRunes
				for cut > maxRunes/2 && runes[cut-1] != ' ' {
					cut--
				}
				if curLen > 0 {
					flush()
				}
				chunks = append(chunks, string(runes[:cut]))
				s = strings.TrimSpace(string(runes[cut:]))
			}
			if curLen+len([]rune(s))+1 > maxRunes && curLen > 0 {
				flush()
			}
			if curLen > 0 {
				cur.WriteString(" ")
				curLen++
			}
			cur.WriteString(s)
			curLen += len([]rune(s))
		}
		flush() // parágrafo novo, pedaço novo (a voz faz uma pausa natural)
	}
	flush()
	return chunks
}

func vozSplitSentences(para string) []string {
	var out []string
	start := 0
	runes := []rune(para)
	for i, r := range runes {
		if (r == '.' || r == '!' || r == '?' || r == ';' || r == ':') &&
			(i+1 == len(runes) || runes[i+1] == ' ') {
			out = append(out, strings.TrimSpace(string(runes[start:i+1])))
			start = i + 1
		}
	}
	if start < len(runes) {
		if rest := strings.TrimSpace(string(runes[start:])); rest != "" {
			out = append(out, rest)
		}
	}
	return out
}

// vozPitchXML envolve o pedaço na marca de tonalidade do SAPI,
// escapando o texto para sinais como < e & não virarem comandos.
func vozPitchXML(text string, pitch int) string {
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(text)
	return fmt.Sprintf(`<pitch absmiddle="%d">%s</pitch>`, pitch, esc)
}

// ---------- ffmpeg embutido (conversão para MP3/OGG) ----------

func vozEnsureFFmpeg() (string, error) {
	local, err := os.UserCacheDir() // %LOCALAPPDATA%
	if err != nil {
		local, _ = os.UserHomeDir()
	}
	dir := filepath.Join(local, "BlocoJS", "ferramentas")
	ffmpeg := filepath.Join(dir, "ffmpeg.exe")
	versionFile := filepath.Join(dir, "versao.txt")
	if data, err := os.ReadFile(versionFile); err == nil &&
		strings.TrimSpace(string(data)) == vozFFmpegVersion {
		if _, err := os.Stat(ffmpeg); err == nil {
			return ffmpeg, nil
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	r, err := gzip.NewReader(bytes.NewReader(vozFFmpegGz))
	if err != nil {
		return "", err
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	tmp := ffmpeg + ".tmp"
	if err := os.WriteFile(tmp, data, 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, ffmpeg); err != nil {
		return "", err
	}
	_ = os.WriteFile(versionFile, []byte(vozFFmpegVersion), 0o644)
	return ffmpeg, nil
}

func vozConvertAudio(ctx context.Context, wavPath, outPath, format string) error {
	ffmpeg, err := vozEnsureFFmpeg()
	if err != nil {
		return fmt.Errorf("não consegui preparar o conversor de áudio")
	}
	var args []string
	switch format {
	case "mp3":
		args = []string{"-y", "-i", wavPath, "-vn",
			"-codec:a", "libmp3lame", "-b:a", "128k", outPath}
	case "ogg":
		args = []string{"-y", "-i", wavPath, "-vn",
			"-codec:a", "libvorbis", "-q:a", "5", outPath}
	default:
		return fmt.Errorf("formato não suportado: %s", format)
	}
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return errVozCancelled
		}
		_ = out
		return fmt.Errorf("não consegui converter o áudio para %s",
			strings.ToUpper(format))
	}
	return nil
}

// ---------- Janela Voz ----------

type vozDialog struct {
	app    *App
	dlg    *walk.Dialog
	engine *vozEngine

	textEdit    *walk.TextEdit
	voiceCombo  *walk.ComboBox
	voices      []vozInfo
	rateSlider  *walk.Slider
	pitchSlider *walk.Slider
	volSlider   *walk.Slider
	rateValue   *walk.Label
	pitchValue  *walk.Label
	volValue    *walk.Label
	speakBtn    *walk.PushButton
	pauseBtn    *walk.PushButton
	stopBtn     *walk.PushButton
	saveBtn     *walk.PushButton
	cancelBtn   *walk.PushButton
	closeBtn    *walk.PushButton
	statusLbl   *walk.Label

	paused   bool
	closed   atomic.Bool
	saving   atomic.Bool
	cancelFn atomic.Value // context.CancelFunc do salvamento
}

func vozClamp(v, min, max int) int {
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

// openVoz abre a janela Voz com o texto inicial (a nota aberta, por exemplo).
func (app *App) openVoz(owner walk.Form, initialText, suggestedName string) {
	v := &vozDialog{app: app, engine: vozGetEngine()}

	// Busca a lista de vozes instaladas (espera a thread do motor).
	var defaultIdx int
	var engineErr error
	v.engine.do(func(st *vozState) {
		v.voices = st.voices
		defaultIdx = st.defaultIdx
		engineErr = st.err
	})

	dlg, _ := walk.NewDialogWithFixedSize(owner)
	v.dlg = dlg
	dlg.SetTitle("Voz — ler em voz alta e salvar áudio")
	dlg.SetSize(walk.Size{Width: 680, Height: 620})
	layout := walk.NewVBoxLayout()
	dlg.SetLayout(layout)

	newLabel(dlg, "Texto para ler (escreva ou cole aqui):")
	textEdit, _ := walk.NewTextEditWithStyle(dlg,
		win.ES_AUTOVSCROLL|win.WS_VSCROLL)
	_ = textEdit.Accessibility().SetName("Texto para ler em voz alta")
	_ = textEdit.Accessibility().SetDescription(
		"Escreva ou cole o texto. Depois aperte Tab para escolher a voz, " +
			"a velocidade, a tonalidade e o volume.")
	if font, err := walk.NewFont("Segoe UI", 12, 0); err == nil {
		textEdit.SetFont(font)
	}
	_ = textEdit.SetText(strings.ReplaceAll(initialText, "\n", "\r\n"))
	layout.SetStretchFactor(textEdit, 1)
	v.textEdit = textEdit

	// Vozes instaladas.
	voiceRow, _ := walk.NewComposite(dlg)
	voiceLayout := walk.NewHBoxLayout()
	voiceLayout.SetMargins(walk.Margins{})
	voiceRow.SetLayout(voiceLayout)
	newLabel(voiceRow, "Voz:")
	voiceCombo, _ := walk.NewComboBox(voiceRow)
	_ = voiceCombo.Accessibility().SetName("Voz")
	_ = voiceCombo.Accessibility().SetDescription(
		"Lista de todas as vozes instaladas no Windows. Use as setas para escolher.")
	names := make([]string, len(v.voices))
	seen := map[string]int{}
	for i, info := range v.voices {
		name := info.Name
		seen[name]++
		if seen[name] > 1 {
			name = fmt.Sprintf("%s (%d)", name, seen[name])
		}
		names[i] = name
	}
	if len(names) == 0 {
		names = []string{"Voz padrão do Windows"}
	}
	_ = voiceCombo.SetModel(names)
	selected := defaultIdx
	if app.cfg.VoiceName != "" {
		for i, info := range v.voices {
			if info.Name == app.cfg.VoiceName {
				selected = i
				break
			}
		}
	}
	if selected < 0 || selected >= len(names) {
		selected = 0
	}
	voiceCombo.SetCurrentIndex(selected)
	voiceLayout.SetStretchFactor(voiceCombo, 1)
	v.voiceCombo = voiceCombo
	voiceCombo.CurrentIndexChanged().Attach(func() {
		idx := voiceCombo.CurrentIndex()
		if idx >= 0 && idx < len(v.voices) {
			app.cfg.VoiceName = v.voices[idx].Name
			app.cfg.save()
			v.setStatus("Voz selecionada: " + v.voices[idx].Name)
		}
	})

	// Velocidade, tonalidade e volume (nessa ordem, como pedido).
	// Os controles deslizantes vão de 0 a 20 por dentro; o valor mostrado
	// e falado é de -10 a 10 (0 é o normal).
	v.rateSlider, v.rateValue = v.addSlider(dlg, "Velocidade",
		"Velocidade da fala, de menos 10 (bem devagar) a 10 (bem rápido). Zero é o normal.",
		0, 20, vozClamp(app.cfg.VoiceRate, -10, 10)+10,
		func(sliderVal int) string { return vozSignedValue(sliderVal - 10) })
	v.pitchSlider, v.pitchValue = v.addSlider(dlg, "Tonalidade",
		"Tonalidade da voz, de menos 10 (mais grave) a 10 (mais aguda). Zero é o normal. Algumas vozes podem ignorar esse ajuste.",
		0, 20, vozClamp(app.cfg.VoicePitch, -10, 10)+10,
		func(sliderVal int) string { return vozSignedValue(sliderVal - 10) })
	v.volSlider, v.volValue = v.addSlider(dlg, "Volume",
		"Volume da voz, de 0 a 100.",
		0, 100, vozClamp(app.cfg.VoiceVolume, 0, 100),
		func(sliderVal int) string { return fmt.Sprintf("%d", sliderVal) })

	// Velocidade, volume e voz valem na hora, mesmo no meio da fala.
	// (A tonalidade vale a partir da próxima vez que apertar Falar.)
	applyLive := func() {
		voiceIdx := voiceCombo.CurrentIndex()
		rate, volume := v.rate(), v.volume()
		select {
		case v.engine.cmds <- func(st *vozState) {
			st.applySettings(voiceIdx, rate, volume)
		}:
		default:
		}
	}
	v.rateSlider.ValueChanged().Attach(applyLive)
	v.volSlider.ValueChanged().Attach(applyLive)
	voiceCombo.CurrentIndexChanged().Attach(applyLive)

	// Botões.
	btnRow, _ := walk.NewComposite(dlg)
	btnLayout := walk.NewHBoxLayout()
	btnLayout.SetMargins(walk.Margins{})
	btnRow.SetLayout(btnLayout)

	v.speakBtn, _ = walk.NewPushButton(btnRow)
	v.speakBtn.SetText("&Falar")
	_ = v.speakBtn.Accessibility().SetName("Falar")
	_ = v.speakBtn.Accessibility().SetDescription("Lê o texto em voz alta com a voz e os ajustes escolhidos.")
	v.speakBtn.Clicked().Attach(func() { v.speak() })

	v.pauseBtn, _ = walk.NewPushButton(btnRow)
	v.pauseBtn.SetText("&Pausar")
	_ = v.pauseBtn.Accessibility().SetName("Pausar ou continuar a fala")
	v.pauseBtn.Clicked().Attach(func() { v.pauseResume() })

	v.stopBtn, _ = walk.NewPushButton(btnRow)
	v.stopBtn.SetText("&Parar")
	_ = v.stopBtn.Accessibility().SetName("Parar a fala")
	v.stopBtn.Clicked().Attach(func() { v.stop() })

	v.saveBtn, _ = walk.NewPushButton(btnRow)
	v.saveBtn.SetText("&Salvar áudio...")
	_ = v.saveBtn.Accessibility().SetName("Salvar áudio")
	_ = v.saveBtn.Accessibility().SetDescription(
		"Salva a leitura do texto num arquivo MP3, WAV ou OGG.")
	v.saveBtn.Clicked().Attach(func() { v.saveAudio(suggestedName) })

	v.cancelBtn, _ = walk.NewPushButton(btnRow)
	v.cancelBtn.SetText("Cancelar salva&mento")
	_ = v.cancelBtn.Accessibility().SetName("Cancelar o salvamento do áudio")
	v.cancelBtn.SetEnabled(false)
	v.cancelBtn.Clicked().Attach(func() {
		if fn, ok := v.cancelFn.Load().(context.CancelFunc); ok && fn != nil {
			fn()
		}
	})

	v.closeBtn, _ = walk.NewPushButton(btnRow)
	v.closeBtn.SetText("&Fechar")
	_ = v.closeBtn.Accessibility().SetName("Fechar a janela Voz")
	v.closeBtn.Clicked().Attach(func() { dlg.Accept() })
	_ = dlg.SetDefaultButton(v.speakBtn)

	v.statusLbl = newLabel(dlg, "Pronto. Aperte Falar para ouvir o texto.")
	_ = v.statusLbl.Accessibility().SetName("Estado da voz")
	if engineErr != nil {
		v.setStatus("Não encontrei nenhuma voz neste computador.")
	}

	// Avisos do motor (terminou de falar etc.) chegam de outra thread.
	v.engine.do(func(st *vozState) {
		st.onStatus = func(status string) {
			if v.closed.Load() {
				return
			}
			dlg.Synchronize(func() {
				if status == "Terminou de falar" {
					v.paused = false
					v.pauseBtn.SetText("&Pausar")
				}
				v.setStatus(status)
			})
		}
	})

	dlg.Closing().Attach(func(canceled *bool, reason walk.CloseReason) {
		v.closed.Store(true)
		v.persistSettings()
		if fn, ok := v.cancelFn.Load().(context.CancelFunc); ok && fn != nil {
			fn()
		}
		v.engine.do(func(st *vozState) {
			st.onStatus = nil
			st.stopLocked()
		})
	})

	_ = textEdit.SetFocus()
	textEdit.SetTextSelection(0, 0)
	dlg.Run()
}

// addSlider cria uma linha "Rótulo: [controle deslizante] valor".
func (v *vozDialog) addSlider(parent walk.Container, label, description string,
	min, max, value int, format func(int) string) (*walk.Slider, *walk.Label) {
	row, _ := walk.NewComposite(parent)
	rowLayout := walk.NewHBoxLayout()
	rowLayout.SetMargins(walk.Margins{})
	row.SetLayout(rowLayout)
	newLabel(row, label+":")
	slider, _ := walk.NewSlider(row)
	slider.SetRange(min, max)
	slider.SetValue(value)
	valueLbl := newLabel(row, format(value))
	update := func() {
		text := format(slider.Value())
		valueLbl.SetText(text)
		_ = slider.Accessibility().SetName(label + ": " + text)
	}
	_ = slider.Accessibility().SetDescription(description)
	update()
	slider.ValueChanged().Attach(update)
	rowLayout.SetStretchFactor(slider, 1)
	return slider, valueLbl
}

func vozSignedValue(n int) string {
	if n > 0 {
		return fmt.Sprintf("+%d", n)
	}
	return fmt.Sprintf("%d", n)
}

func (v *vozDialog) rate() int   { return v.rateSlider.Value() - 10 }
func (v *vozDialog) pitch() int  { return v.pitchSlider.Value() - 10 }
func (v *vozDialog) volume() int { return v.volSlider.Value() }

func (v *vozDialog) persistSettings() {
	v.app.cfg.VoiceRate = v.rate()
	v.app.cfg.VoicePitch = v.pitch()
	v.app.cfg.VoiceVolume = v.volume()
	if idx := v.voiceCombo.CurrentIndex(); idx >= 0 && idx < len(v.voices) {
		v.app.cfg.VoiceName = v.voices[idx].Name
	}
	v.app.cfg.save()
}

func (v *vozDialog) setStatus(status string) {
	v.statusLbl.SetText(status)
	_ = v.statusLbl.Accessibility().SetName("Estado da voz: " + status)
	// Avisa o leitor de tela que o estado mudou (evento MSAA).
	user32 := syscall.NewLazyDLL("user32.dll")
	notify := user32.NewProc("NotifyWinEvent")
	notify.Call(0x800C, // EVENT_OBJECT_NAMECHANGE
		uintptr(v.statusLbl.Handle()), uintptr(^uintptr(3)), 0) // OBJID_CLIENT, CHILDID_SELF
}

func (v *vozDialog) chunks() []string {
	return vozSplitText(v.textEdit.Text(), 800)
}

func (v *vozDialog) speak() {
	if v.saving.Load() {
		return
	}
	chunks := v.chunks()
	if len(chunks) == 0 {
		v.setStatus("Não há texto para ler. Escreva ou cole um texto primeiro.")
		_ = v.textEdit.SetFocus()
		return
	}
	v.persistSettings()
	voiceIdx := v.voiceCombo.CurrentIndex()
	rate, pitch, volume := v.rate(), v.pitch(), v.volume()
	var err error
	v.engine.do(func(st *vozState) {
		st.applySettings(voiceIdx, rate, volume)
		err = st.speakChunks(chunks, pitch)
	})
	if err != nil {
		walk.MsgBox(v.dlg, "Voz", "Não consegui falar.\n\n"+err.Error(),
			walk.MsgBoxOK|walk.MsgBoxIconError)
		v.setStatus("Não consegui falar.")
		return
	}
	v.paused = false
	v.pauseBtn.SetText("&Pausar")
	v.setStatus("Falando...")
}

func (v *vozDialog) pauseResume() {
	var speaking bool
	v.engine.do(func(st *vozState) {
		speaking = st.speaking
		if !st.speaking || st.voice == nil {
			return
		}
		if st.paused {
			vozComCall(st.voice, vozIdxResume)
			st.paused = false
			st.startedAt = time.Now()
		} else {
			vozComCall(st.voice, vozIdxPause)
			st.paused = true
		}
		v.paused = st.paused
	})
	if !speaking {
		v.setStatus("Não está falando agora. Aperte Falar para começar.")
		return
	}
	if v.paused {
		v.pauseBtn.SetText("&Continuar")
		v.setStatus("Pausado")
	} else {
		v.pauseBtn.SetText("&Pausar")
		v.setStatus("Falando...")
	}
}

func (v *vozDialog) stop() {
	v.engine.do(func(st *vozState) { st.stopLocked() })
	v.paused = false
	v.pauseBtn.SetText("&Pausar")
	v.setStatus("Parou de falar.")
}

// saveAudio pergunta onde salvar e grava o áudio em segundo plano.
func (v *vozDialog) saveAudio(suggestedName string) {
	if v.saving.Load() {
		return
	}
	chunks := v.chunks()
	if len(chunks) == 0 {
		v.setStatus("Não há texto para salvar. Escreva ou cole um texto primeiro.")
		_ = v.textEdit.SetFocus()
		return
	}
	name := vozSafeFileName(suggestedName)
	if name == "" {
		name = "audio-da-nota"
	}
	dlg := &walk.FileDialog{
		Title:       "Salvar áudio",
		Filter:      "Áudio MP3 (*.mp3)|*.mp3|Áudio WAV (*.wav)|*.wav|Áudio OGG (*.ogg)|*.ogg",
		FilterIndex: 1,
		FilePath:    name + ".mp3",
		Flags:       win.OFN_OVERWRITEPROMPT,
	}
	ok, err := dlg.ShowSave(v.dlg)
	if err != nil || !ok {
		return
	}
	path := dlg.FilePath
	format := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	if format != "mp3" && format != "wav" && format != "ogg" {
		switch dlg.FilterIndex {
		case 2:
			format = "wav"
		case 3:
			format = "ogg"
		default:
			format = "mp3"
		}
		path += "." + format
	}

	v.persistSettings()
	voiceIdx := v.voiceCombo.CurrentIndex()
	rate, pitch, volume := v.rate(), v.pitch(), v.volume()

	ctx, cancel := context.WithCancel(context.Background())
	v.cancelFn.Store(cancel)
	v.saving.Store(true)
	v.setSavingUI(true)
	v.setStatus("Salvando áudio... 0%")

	go func() {
		err := v.doSave(ctx, path, format, chunks, voiceIdx, rate, pitch, volume)
		if v.closed.Load() {
			return
		}
		v.dlg.Synchronize(func() {
			v.saving.Store(false)
			v.setSavingUI(false)
			switch {
			case err == errVozCancelled:
				v.setStatus("Salvamento cancelado.")
			case err != nil:
				v.setStatus("Não consegui salvar o áudio.")
				walk.MsgBox(v.dlg, "Salvar áudio",
					"Não consegui salvar o áudio.\n\n"+err.Error(),
					walk.MsgBoxOK|walk.MsgBoxIconError)
			default:
				v.setStatus("Áudio salvo: " + filepath.Base(path))
				walk.MsgBox(v.dlg, "Salvar áudio",
					"Áudio salvo com sucesso:\n"+path,
					walk.MsgBoxOK|walk.MsgBoxIconInformation)
			}
		})
	}()
}

func (v *vozDialog) setSavingUI(saving bool) {
	v.speakBtn.SetEnabled(!saving)
	v.pauseBtn.SetEnabled(!saving)
	v.stopBtn.SetEnabled(!saving)
	v.saveBtn.SetEnabled(!saving)
	v.cancelBtn.SetEnabled(saving)
}

// doSave grava o WAV temporário com a voz e converte se for MP3/OGG.
// O arquivo final só aparece pronto no fim (nada de arquivo pela metade).
func (v *vozDialog) doSave(ctx context.Context, path, format string,
	chunks []string, voiceIdx, rate, pitch, volume int) error {
	dir := filepath.Dir(path)
	tmpWav := filepath.Join(dir, ".blocojs-voz-temp.wav")
	tmpOut := filepath.Join(dir, ".blocojs-voz-temp."+format)
	defer os.Remove(tmpWav)
	if format != "wav" {
		defer os.Remove(tmpOut)
	}

	lastPct := -1
	progress := func(pct int) {
		// A gravação da voz é a maior parte do trabalho: 0 a 90%.
		shown := pct * 90 / 100
		if shown != lastPct {
			lastPct = shown
			if v.closed.Load() {
				return
			}
			v.dlg.Synchronize(func() {
				v.setStatus(fmt.Sprintf("Salvando áudio... %d%%", shown))
			})
		}
	}

	var saveErr error
	v.engine.do(func(st *vozState) {
		st.applySettings(voiceIdx, rate, volume)
		saveErr = st.saveWAV(tmpWav, chunks, pitch, progress,
			func() bool { return ctx.Err() != nil })
	})
	if saveErr != nil {
		return saveErr
	}

	finalTmp := tmpWav
	if format != "wav" && !v.closed.Load() {
		v.dlg.Synchronize(func() {
			v.setStatus(fmt.Sprintf("Convertendo para %s...",
				strings.ToUpper(format)))
		})
		if err := vozConvertAudio(ctx, tmpWav, tmpOut, format); err != nil {
			return err
		}
		finalTmp = tmpOut
	}

	_ = os.Remove(path) // o diálogo já confirmou a substituição
	if err := os.Rename(finalTmp, path); err != nil {
		// Pastas diferentes ou arquivo aberto: copia o conteúdo.
		data, readErr := os.ReadFile(finalTmp)
		if readErr != nil {
			return fmt.Errorf("não consegui gravar o arquivo final")
		}
		if writeErr := os.WriteFile(path, data, 0o644); writeErr != nil {
			return fmt.Errorf("não consegui gravar o arquivo final")
		}
	}
	return nil
}

func vozSafeFileName(name string) string {
	name = strings.TrimSpace(name)
	replacer := strings.NewReplacer(
		`\`, "-", "/", "-", ":", "-", "*", "-", "?", "-",
		`"`, "-", "<", "-", ">", "-", "|", "-")
	name = strings.TrimSpace(replacer.Replace(name))
	if len([]rune(name)) > 60 {
		name = strings.TrimSpace(string([]rune(name)[:60]))
	}
	return name
}
