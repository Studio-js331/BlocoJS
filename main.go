// BlocoJS - programa de notas acessível, por Juliano Santos (Studio JS).
// Feito para o Juliano: tudo pelo teclado, com leitor de tela.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/lxn/walk"
	"github.com/lxn/win"
)

const appVersion = "4.0"

type Item struct {
	Text string `json:"text"`
	Done bool   `json:"done"`
}

type Note struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Text     string    `json:"text"`
	Items    []Item    `json:"items,omitempty"`
	IsList   bool      `json:"isList"`
	Color    int       `json:"color"`
	Pinned   bool      `json:"pinned"`
	Archived bool      `json:"archived"`
	Trashed  bool      `json:"trashed"`
	Updated  time.Time `json:"updated"`
}

type colorDef struct {
	Name string
	BG   walk.Color
}

var noteColors = []colorDef{
	{"Branco", walk.RGB(255, 255, 255)},
	{"Amarelo", walk.RGB(255, 244, 179)},
	{"Verde", walk.RGB(204, 255, 144)},
	{"Azul", walk.RGB(167, 255, 235)},
	{"Rosa", walk.RGB(248, 187, 208)},
	{"Roxo", walk.RGB(209, 196, 233)},
	{"Laranja", walk.RGB(255, 224, 178)},
	{"Cinza", walk.RGB(232, 234, 237)},
	{"Marrom", walk.RGB(215, 204, 200)},
}

func configDir() string {
	cfg, _ := os.UserConfigDir()
	dir := filepath.Join(cfg, "BlocoJS")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

type settings struct {
	AutoUpdate  bool   `json:"autoUpdate"`
	VoiceName   string `json:"voiceName,omitempty"`
	VoiceRate   int    `json:"voiceRate"`
	VoicePitch  int    `json:"voicePitch"`
	VoiceVolume int    `json:"voiceVolume"`
}

func loadSettings() settings {
	s := settings{AutoUpdate: true, VoiceVolume: 100}
	data, err := os.ReadFile(filepath.Join(configDir(), "config.json"))
	if err == nil {
		_ = json.Unmarshal(data, &s)
	}
	return s
}

func (s settings) save() {
	data, _ := json.MarshalIndent(s, "", "  ")
	_ = os.WriteFile(filepath.Join(configDir(), "config.json"), data, 0o644)
}

type App struct {
	mw         *walk.MainWindow
	searchEdit *walk.LineEdit
	viewCombo  *walk.ComboBox
	listBox    *walk.ListBox
	statusItem *walk.StatusBarItem
	cfg        settings

	notes   []*Note
	visible []*Note
	view    int // 0 notas, 1 arquivadas, 2 lixeira
}

func main() {
	defer crashGuard("BlocoJS")
	app := &App{cfg: loadSettings()}
	app.loadNotes()

	mw, err := walk.NewMainWindow()
	if err != nil {
		panic(err)
	}
	app.mw = mw
	mw.SetTitle("BlocoJS — suas notas")
	mw.SetSize(walk.Size{Width: 920, Height: 640})
	mw.SetMinMaxSize(walk.Size{Width: 520, Height: 380}, walk.Size{})
	if icon, err := walk.NewIconFromResourceId(1); err == nil {
		mw.SetIcon(icon)
	}
	if brush, err := walk.NewSolidColorBrush(walk.RGB(248, 249, 250)); err == nil {
		mw.SetBackground(brush)
	}
	layout := walk.NewVBoxLayout()
	mw.SetLayout(layout)

	// barra superior: busca + nova nota + nova lista
	topRow, _ := walk.NewComposite(mw)
	topLayout := walk.NewHBoxLayout()
	topLayout.SetMargins(walk.Margins{})
	topRow.SetLayout(topLayout)

	search, _ := walk.NewLineEdit(topRow)
	search.SetCueBanner("Pesquisar notas")
	_ = search.Accessibility().SetName("Pesquisar notas")
	search.TextChanged().Attach(func() { app.refreshList() })
	app.searchEdit = search

	newBtn, _ := walk.NewPushButton(topRow)
	newBtn.SetText("&Nova nota")
	newBtn.Clicked().Attach(func() { app.newNote(false) })

	newListBtn, _ := walk.NewPushButton(topRow)
	newListBtn.SetText("Nova &lista")
	newListBtn.Clicked().Attach(func() { app.newNote(true) })

	// linha da tela atual
	viewRow, _ := walk.NewComposite(mw)
	viewLayout := walk.NewHBoxLayout()
	viewLayout.SetMargins(walk.Margins{})
	viewRow.SetLayout(viewLayout)
	newLabel(viewRow, "Tela:")
	combo, _ := walk.NewComboBox(viewRow)
	_ = combo.SetModel([]string{"Notas", "Arquivadas", "Lixeira"})
	combo.SetCurrentIndex(0)
	_ = combo.Accessibility().SetName("Tela: notas, arquivadas ou lixeira")
	combo.CurrentIndexChanged().Attach(func() {
		app.view = combo.CurrentIndex()
		app.refreshList()
	})
	app.viewCombo = combo
	walk.NewHSpacer(viewRow)
	newLabel(viewRow, "Enter abre a nota. F1 mostra os atalhos.")

	listBox, _ := walk.NewListBox(mw)
	_ = listBox.Accessibility().SetName("Lista de notas")
	listBox.ItemActivated().Attach(func() { app.openSelected() })
	listBox.KeyDown().Attach(func(key walk.Key) {
		switch key {
		case walk.KeyReturn:
			app.openSelected()
		case walk.KeyDelete:
			app.deleteSelected()
		case walk.KeyF9:
			app.openSelectedVoz()
		}
	})
	app.listBox = listBox

	sb, _ := walk.NewStatusBar(mw)
	item := walk.NewStatusBarItem()
	item.SetWidth(700)
	_ = sb.Items().Add(item)
	app.statusItem = item

	app.buildMenu()
	app.refreshList()
	_ = listBox.SetFocus()
	if len(app.visible) > 0 {
		listBox.SetCurrentIndex(0)
	}

	if app.cfg.AutoUpdate {
		go func() {
			time.Sleep(2 * time.Second)
			checkForUpdates(app, false)
		}()
	}
	mw.Run()
}

// ---------- dados ----------

func notesPath() string {
	return filepath.Join(configDir(), "notas.json")
}

func (app *App) loadNotes() {
	data, err := os.ReadFile(notesPath())
	if err == nil {
		_ = json.Unmarshal(data, &app.notes)
	}
	if len(app.notes) == 0 {
		now := time.Now()
		app.notes = []*Note{
			{ID: newID(), Title: "Bem-vindo ao BlocoJS",
				Text: "Aqui você guarda suas notas, listas de tarefas e ideias. " +
					"Tudo fica salvo automaticamente neste computador.\n\n" +
					"Ctrl+N cria uma nota nova e Ctrl+Alt+N cria uma lista de tarefas.\n" +
					"Cada nota pode ter uma cor, ser fixada no topo ou arquivada.\n" +
					"Ctrl+F pesquisa nas notas, Enter abre a nota selecionada " +
					"e F1 mostra todos os atalhos.",
				Color: 1, Pinned: true, Updated: now},
			{ID: newID(), Title: "Lista de exemplo", IsList: true, Color: 2,
				Items: []Item{
					{Text: "Testar o BlocoJS", Done: true},
					{Text: "Criar minha primeira nota"},
					{Text: "Organizar as ideias do livro"},
				}, Updated: now.Add(-time.Minute)},
			{ID: newID(), Title: "Ideias",
				Text:  "Anote aqui as ideias que forem aparecendo. Cada nota pode ter uma cor, ser fixada no topo ou arquivada.",
				Color: 4, Updated: now.Add(-2 * time.Minute)},
		}
		app.saveNotes()
	}
}

func (app *App) saveNotes() {
	data, _ := json.MarshalIndent(app.notes, "", "  ")
	_ = os.WriteFile(notesPath(), data, 0o644)
}

func newID() string {
	return fmt.Sprintf("%d", time.Now().UnixNano())
}

func normalize(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch r {
		case 'á', 'à', 'â', 'ã', 'ä':
			r = 'a'
		case 'é', 'è', 'ê', 'ë':
			r = 'e'
		case 'í', 'ì', 'î', 'ï':
			r = 'i'
		case 'ó', 'ò', 'ô', 'õ', 'ö':
			r = 'o'
		case 'ú', 'ù', 'û', 'ü':
			r = 'u'
		case 'ç':
			r = 'c'
		case 'ñ':
			r = 'n'
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (n *Note) matches(query string) bool {
	if query == "" {
		return true
	}
	hay := normalize(n.Title + " " + n.Text)
	for _, it := range n.Items {
		hay += " " + normalize(it.Text)
	}
	return strings.Contains(hay, normalize(query))
}

func (n *Note) summary() string {
	var parts []string
	if n.Pinned {
		parts = append(parts, "Fixada")
	}
	title := strings.TrimSpace(n.Title)
	if title == "" {
		title = "Sem título"
	}
	parts = append(parts, title)
	if n.IsList {
		done := 0
		for _, it := range n.Items {
			if it.Done {
				done++
			}
		}
		parts = append(parts, fmt.Sprintf("lista com %d item(ns), %d feito(s)", len(n.Items), done))
		if len(n.Items) > 0 {
			parts = append(parts, n.Items[0].Text)
		}
	} else {
		text := strings.Join(strings.Fields(n.Text), " ")
		if len([]rune(text)) > 90 {
			text = string([]rune(text)[:90]) + "..."
		}
		if text != "" {
			parts = append(parts, text)
		}
	}
	if n.Color > 0 && n.Color < len(noteColors) {
		parts = append(parts, "cor "+strings.ToLower(noteColors[n.Color].Name))
	}
	return strings.Join(parts, ". ")
}

func (app *App) refreshList() {
	query := ""
	if app.searchEdit != nil {
		query = strings.TrimSpace(app.searchEdit.Text())
	}
	app.visible = nil
	for _, n := range app.notes {
		switch app.view {
		case 0:
			if n.Archived || n.Trashed {
				continue
			}
		case 1:
			if !n.Archived || n.Trashed {
				continue
			}
		case 2:
			if !n.Trashed {
				continue
			}
		}
		if n.matches(query) {
			app.visible = append(app.visible, n)
		}
	}
	sort.SliceStable(app.visible, func(i, j int) bool {
		if app.visible[i].Pinned != app.visible[j].Pinned {
			return app.visible[i].Pinned
		}
		return app.visible[i].Updated.After(app.visible[j].Updated)
	})
	labels := make([]string, len(app.visible))
	for i, n := range app.visible {
		labels[i] = n.summary()
	}
	if len(labels) == 0 {
		switch app.view {
		case 1:
			labels = []string{"Nenhuma nota arquivada."}
		case 2:
			labels = []string{"Lixeira vazia."}
		default:
			labels = []string{"Nenhuma nota aqui. Aperte Ctrl+N para criar a primeira."}
		}
	}
	_ = app.listBox.SetModel(labels)
	if len(app.visible) > 0 {
		app.listBox.SetCurrentIndex(0)
	}
	viewNames := []string{"Notas", "Arquivadas", "Lixeira"}
	_ = app.statusItem.SetText(fmt.Sprintf("%s: %d nota(s)", viewNames[app.view], len(app.visible)))
}

func (app *App) selected() *Note {
	idx := app.listBox.CurrentIndex()
	if idx < 0 || idx >= len(app.visible) {
		return nil
	}
	return app.visible[idx]
}

func (app *App) newNote(isList bool) {
	n := &Note{ID: newID(), IsList: isList, Color: 1, Updated: time.Now()}
	if isList {
		n.Items = []Item{{}}
	}
	app.notes = append([]*Note{n}, app.notes...)
	app.view = 0
	app.viewCombo.SetCurrentIndex(0)
	app.saveNotes()
	app.refreshList()
	app.editNote(n)
}

func (app *App) openSelected() {
	if n := app.selected(); n != nil {
		app.editNote(n)
	}
}

func (app *App) deleteSelected() {
	n := app.selected()
	if n == nil {
		return
	}
	if app.view == 2 {
		result := walk.MsgBox(app.mw, "BlocoJS",
			"Apagar esta nota para sempre?\n\n"+n.summary(),
			walk.MsgBoxYesNo|walk.MsgBoxIconWarning)
		if result != walk.DlgCmdYes {
			return
		}
		for i, other := range app.notes {
			if other == n {
				app.notes = append(app.notes[:i], app.notes[i+1:]...)
				break
			}
		}
	} else {
		n.Trashed = true
		n.Updated = time.Now()
	}
	app.saveNotes()
	app.refreshList()
}

func (app *App) togglePin() {
	if n := app.selected(); n != nil {
		n.Pinned = !n.Pinned
		n.Updated = time.Now()
		app.saveNotes()
		app.refreshList()
	}
}

func (app *App) toggleArchive() {
	if n := app.selected(); n != nil {
		n.Archived = !n.Archived
		n.Updated = time.Now()
		app.saveNotes()
		app.refreshList()
	}
}

func (app *App) cycleColor() {
	if n := app.selected(); n != nil {
		n.Color = (n.Color + 1) % len(noteColors)
		n.Updated = time.Now()
		app.saveNotes()
		app.refreshList()
		_ = app.statusItem.SetText("Cor da nota: " + noteColors[n.Color].Name)
	}
}

// ---------- editor da nota ----------

type itemRow struct {
	check *walk.CheckBox
	edit  *walk.LineEdit
}

func (app *App) editNote(n *Note) {
	dlg, _ := walk.NewDialogWithFixedSize(app.mw)
	dlg.SetTitle("Editar nota")
	dlg.SetSize(walk.Size{Width: 640, Height: 560})
	layout := walk.NewVBoxLayout()
	dlg.SetLayout(layout)
	if brush, err := walk.NewSolidColorBrush(noteColors[n.Color].BG); err == nil {
		dlg.SetBackground(brush)
	}

	titleEdit, _ := walk.NewLineEdit(dlg)
	titleEdit.SetCueBanner("Título")
	_ = titleEdit.Accessibility().SetName("Título da nota")
	_ = titleEdit.SetText(n.Title)
	if font, err := walk.NewFont("Segoe UI", 14, walk.FontBold); err == nil {
		titleEdit.SetFont(font)
	}

	var textEdit *walk.TextEdit
	var rows []*itemRow
	var itemsHost *walk.Composite

	if n.IsList {
		itemsHost, _ = walk.NewComposite(dlg)
		itemsLayout := walk.NewVBoxLayout()
		itemsLayout.SetMargins(walk.Margins{})
		itemsHost.SetLayout(itemsLayout)
		var addRow func(item Item, focus bool)
		addRow = func(item Item, focus bool) {
			rowComposite, _ := walk.NewComposite(itemsHost)
			rowLayout := walk.NewHBoxLayout()
			rowLayout.SetMargins(walk.Margins{})
			rowComposite.SetLayout(rowLayout)
			check, _ := walk.NewCheckBox(rowComposite)
			_ = check.Accessibility().SetName("Item feito")
			if item.Done {
				check.SetCheckState(walk.CheckChecked)
			}
			edit, _ := walk.NewLineEdit(rowComposite)
			edit.SetCueBanner("Item da lista")
			_ = edit.Accessibility().SetName("Item da lista")
			_ = edit.SetText(item.Text)
			edit.KeyDown().Attach(func(key walk.Key) {
				if key == walk.KeyReturn {
					addRow(Item{}, true)
				}
			})
			removeBtn, _ := walk.NewPushButton(rowComposite)
			removeBtn.SetText("&Remover")
			_ = removeBtn.Accessibility().SetName("Remover item")
			r := &itemRow{check: check, edit: edit}
			rows = append(rows, r)
			removeBtn.Clicked().Attach(func() {
				for i, other := range rows {
					if other == r {
						rows = append(rows[:i], rows[i+1:]...)
						break
					}
				}
				rowComposite.Dispose()
				itemsHost.RequestLayout()
			})
			itemsHost.RequestLayout()
			if focus {
				_ = edit.SetFocus()
			}
		}
		if len(n.Items) == 0 {
			addRow(Item{}, false)
		}
		for _, item := range n.Items {
			addRow(item, false)
		}
		addBtn, _ := walk.NewPushButton(dlg)
		addBtn.SetText("&Adicionar item")
		addBtn.Clicked().Attach(func() { addRow(Item{}, true) })
	} else {
		textEdit, _ = walk.NewTextEditWithStyle(dlg,
			win.ES_AUTOVSCROLL|win.WS_VSCROLL)
		_ = textEdit.Accessibility().SetName("Texto da nota")
		if font, err := walk.NewFont("Segoe UI", 12, 0); err == nil {
			textEdit.SetFont(font)
		}
		_ = textEdit.SetText(strings.ReplaceAll(n.Text, "\n", "\r\n"))
	}

	// linha de opções: cor + ações
	optRow, _ := walk.NewComposite(dlg)
	optLayout := walk.NewHBoxLayout()
	optLayout.SetMargins(walk.Margins{})
	optRow.SetLayout(optLayout)
	newLabel(optRow, "Cor:")
	colorCombo, _ := walk.NewComboBox(optRow)
	names := make([]string, len(noteColors))
	for i, c := range noteColors {
		names[i] = c.Name
	}
	_ = colorCombo.SetModel(names)
	colorCombo.SetCurrentIndex(n.Color)
	_ = colorCombo.Accessibility().SetName("Cor da nota")
	colorCombo.CurrentIndexChanged().Attach(func() {
		if brush, err := walk.NewSolidColorBrush(noteColors[colorCombo.CurrentIndex()].BG); err == nil {
			dlg.SetBackground(brush)
		}
	})
	walk.NewHSpacer(optRow)

	pinBtn, _ := walk.NewPushButton(optRow)
	if n.Pinned {
		pinBtn.SetText("Des&fixar")
	} else {
		pinBtn.SetText("&Fixar")
	}
	archiveBtn, _ := walk.NewPushButton(optRow)
	if n.Archived {
		archiveBtn.SetText("Desar&quivar")
	} else {
		archiveBtn.SetText("Ar&quivar")
	}
	trashBtn, _ := walk.NewPushButton(optRow)
	if n.Trashed {
		trashBtn.SetText("Res&taurar")
	} else {
		trashBtn.SetText("&Lixeira")
	}
	vozBtn, _ := walk.NewPushButton(optRow)
	vozBtn.SetText("Ler em vo&z")
	_ = vozBtn.Accessibility().SetName("Ler em voz alta e salvar áudio")
	vozBtn.Clicked().Attach(func() {
		// Lê direto dos campos, para valer o que ainda não foi salvo.
		text := ""
		if n.IsList {
			var parts []string
			for _, r := range rows {
				itemText := strings.TrimSpace(r.edit.Text())
				if itemText == "" {
					continue
				}
				if r.check.CheckState() == walk.CheckChecked {
					parts = append(parts, itemText+", feito")
				} else {
					parts = append(parts, itemText)
				}
			}
			text = strings.Join(parts, ". ")
		} else {
			text = strings.ReplaceAll(textEdit.Text(), "\r\n", "\n")
		}
		app.openVoz(dlg, text, strings.TrimSpace(titleEdit.Text()))
	})
	closeBtn, _ := walk.NewPushButton(optRow)
	closeBtn.SetText("&Fechar")
	_ = dlg.SetDefaultButton(closeBtn)

	save := func() {
		n.Title = strings.TrimSpace(titleEdit.Text())
		if n.IsList {
			n.Items = nil
			for _, r := range rows {
				text := strings.TrimSpace(r.edit.Text())
				if text == "" && r.check.CheckState() != walk.CheckChecked {
					continue
				}
				n.Items = append(n.Items, Item{
					Text: text,
					Done: r.check.CheckState() == walk.CheckChecked,
				})
			}
		} else {
			n.Text = strings.ReplaceAll(textEdit.Text(), "\r\n", "\n")
		}
		n.Color = colorCombo.CurrentIndex()
		n.Updated = time.Now()
		app.saveNotes()
	}
	pinBtn.Clicked().Attach(func() {
		n.Pinned = !n.Pinned
		save()
		dlg.Accept()
	})
	archiveBtn.Clicked().Attach(func() {
		n.Archived = !n.Archived
		save()
		dlg.Accept()
	})
	trashBtn.Clicked().Attach(func() {
		n.Trashed = !n.Trashed
		save()
		dlg.Accept()
	})
	closeBtn.Clicked().Attach(func() {
		save()
		dlg.Accept()
	})
	dlg.Closing().Attach(func(canceled *bool, reason walk.CloseReason) {
		save()
	})

	_ = titleEdit.SetFocus()
	dlg.Run()
	app.refreshList()
	_ = app.listBox.SetFocus()
}

// openSelectedVoz abre a janela Voz com o texto da nota selecionada.
func (app *App) openSelectedVoz() {
	n := app.selected()
	if n == nil {
		app.openVoz(app.mw, "", "")
		return
	}
	text := n.Text
	if n.IsList {
		var parts []string
		for _, item := range n.Items {
			if item.Done {
				parts = append(parts, item.Text+", feito")
			} else {
				parts = append(parts, item.Text)
			}
		}
		text = strings.Join(parts, ". ")
	}
	app.openVoz(app.mw, text, n.Title)
}

// ---------- importar / exportar ----------

func (app *App) importFile() {
	dlg := &walk.FileDialog{
		Title:  "Importar nota ou backup",
		Filter: "Notas e backup (*.txt;*.md;*.json)|*.txt;*.md;*.json|Todos os arquivos (*.*)|*.*",
	}
	ok, err := dlg.ShowOpen(app.mw)
	if err != nil || !ok {
		return
	}
	data, err := os.ReadFile(dlg.FilePath)
	if err != nil {
		walk.MsgBox(app.mw, "BlocoJS", "Não foi possível ler o arquivo.",
			walk.MsgBoxOK|walk.MsgBoxIconError)
		return
	}
	if strings.HasSuffix(strings.ToLower(dlg.FilePath), ".json") {
		var imported []*Note
		if json.Unmarshal(data, &imported) != nil {
			walk.MsgBox(app.mw, "BlocoJS", "Esse arquivo não é um backup válido do BlocoJS.",
				walk.MsgBoxOK|walk.MsgBoxIconError)
			return
		}
		existing := map[string]bool{}
		for _, n := range app.notes {
			existing[n.ID] = true
		}
		added := 0
		for _, n := range imported {
			if !existing[n.ID] {
				app.notes = append(app.notes, n)
				added++
			}
		}
		app.saveNotes()
		app.refreshList()
		walk.MsgBox(app.mw, "BlocoJS",
			fmt.Sprintf("Importei %d nota(s) do backup.", added),
			walk.MsgBoxOK|walk.MsgBoxIconInformation)
		return
	}
	title := strings.TrimSuffix(filepath.Base(dlg.FilePath), filepath.Ext(dlg.FilePath))
	n := &Note{ID: newID(), Title: title, Text: string(data), Color: 1, Updated: time.Now()}
	app.notes = append([]*Note{n}, app.notes...)
	app.saveNotes()
	app.view = 0
	app.viewCombo.SetCurrentIndex(0)
	app.refreshList()
	walk.MsgBox(app.mw, "BlocoJS", "Nota importada: "+title,
		walk.MsgBoxOK|walk.MsgBoxIconInformation)
}

func (app *App) exportBackup() {
	dlg := &walk.FileDialog{
		Title:    "Exportar backup das notas",
		Filter:   "Backup do BlocoJS (*.json)|*.json",
		FilePath: "backup-blocojs.json",
	}
	ok, err := dlg.ShowSave(app.mw)
	if err != nil || !ok {
		return
	}
	data, _ := json.MarshalIndent(app.notes, "", "  ")
	if err := os.WriteFile(dlg.FilePath, data, 0o644); err != nil {
		walk.MsgBox(app.mw, "BlocoJS", "Não foi possível salvar o backup.",
			walk.MsgBoxOK|walk.MsgBoxIconError)
		return
	}
	walk.MsgBox(app.mw, "BlocoJS", "Backup salvo com sucesso.",
		walk.MsgBoxOK|walk.MsgBoxIconInformation)
}

// ---------- menus e ajuda ----------

func newLabel(parent walk.Container, text string) *walk.Label {
	lbl, _ := walk.NewLabel(parent)
	lbl.SetText(text)
	return lbl
}

func (app *App) addAction(menu *walk.Menu, text string, shortcut walk.Shortcut, handler func()) *walk.Action {
	action := walk.NewAction()
	action.SetText(text)
	if shortcut.Key != 0 {
		_ = action.SetShortcut(shortcut)
	}
	action.Triggered().Attach(handler)
	_ = menu.Actions().Add(action)
	return action
}

func (app *App) buildMenu() {
	menuBar := app.mw.Menu()
	addMenu := func(text string) *walk.Menu {
		m, _ := walk.NewMenu()
		act, _ := menuBar.Actions().AddMenu(m)
		act.SetText(text)
		return m
	}

	fileMenu := addMenu("A&rquivo")
	app.addAction(fileMenu, "&Nova nota\tCtrl+N",
		walk.Shortcut{Modifiers: walk.ModControl, Key: walk.KeyN},
		func() { app.newNote(false) })
	app.addAction(fileMenu, "Nova &lista\tCtrl+Alt+N",
		walk.Shortcut{Modifiers: walk.ModControl | walk.ModAlt, Key: walk.KeyN},
		func() { app.newNote(true) })
	_ = fileMenu.Actions().Add(walk.NewSeparatorAction())
	app.addAction(fileMenu, "&Importar nota ou backup...\tCtrl+O",
		walk.Shortcut{Modifiers: walk.ModControl, Key: walk.KeyO},
		func() { app.importFile() })
	app.addAction(fileMenu, "&Exportar backup...\tCtrl+E",
		walk.Shortcut{Modifiers: walk.ModControl, Key: walk.KeyE},
		func() { app.exportBackup() })
	_ = fileMenu.Actions().Add(walk.NewSeparatorAction())
	app.addAction(fileMenu, "Sai&r\tAlt+F4", walk.Shortcut{},
		func() { app.mw.Close() })

	noteMenu := addMenu("No&ta")
	app.addAction(noteMenu, "&Abrir nota\tEnter",
		walk.Shortcut{Key: walk.KeyReturn},
		func() { app.openSelected() })
	app.addAction(noteMenu, "Ler em &voz...\tCtrl+Shift+V",
		walk.Shortcut{Modifiers: walk.ModControl | walk.ModShift, Key: walk.KeyV},
		func() { app.openSelectedVoz() })
	app.addAction(noteMenu, "&Fixar ou desfixar\tCtrl+Alt+F",
		walk.Shortcut{Modifiers: walk.ModControl | walk.ModAlt, Key: walk.KeyF},
		func() { app.togglePin() })
	app.addAction(noteMenu, "Ar&quivar ou desarquivar\tCtrl+Alt+A",
		walk.Shortcut{Modifiers: walk.ModControl | walk.ModAlt, Key: walk.KeyA},
		func() { app.toggleArchive() })
	app.addAction(noteMenu, "Trocar a &cor\tCtrl+Alt+C",
		walk.Shortcut{Modifiers: walk.ModControl | walk.ModAlt, Key: walk.KeyC},
		func() { app.cycleColor() })
	app.addAction(noteMenu, "Mandar para a &lixeira\tDelete",
		walk.Shortcut{Key: walk.KeyDelete},
		func() { app.deleteSelected() })

	viewMenu := addMenu("E&xibir")
	app.addAction(viewMenu, "&Notas\tCtrl+1",
		walk.Shortcut{Modifiers: walk.ModControl, Key: walk.Key1},
		func() { app.viewCombo.SetCurrentIndex(0) })
	app.addAction(viewMenu, "Ar&quivadas\tCtrl+2",
		walk.Shortcut{Modifiers: walk.ModControl, Key: walk.Key2},
		func() { app.viewCombo.SetCurrentIndex(1) })
	app.addAction(viewMenu, "&Lixeira\tCtrl+3",
		walk.Shortcut{Modifiers: walk.ModControl, Key: walk.Key3},
		func() { app.viewCombo.SetCurrentIndex(2) })
	app.addAction(viewMenu, "&Pesquisar\tCtrl+F",
		walk.Shortcut{Modifiers: walk.ModControl, Key: walk.KeyF},
		func() { _ = app.searchEdit.SetFocus() })

	helpMenu := addMenu("&Ajuda")
	app.addAction(helpMenu, "&Atalhos do teclado\tF1",
		walk.Shortcut{Key: walk.KeyF1},
		func() { app.showShortcuts() })
	app.addAction(helpMenu, "&Verificar atualizações...",
		walk.Shortcut{},
		func() { checkForUpdates(app, true) })
	autoAction := app.addAction(helpMenu, "Verificar atualizações ao &abrir",
		walk.Shortcut{}, func() {})
	autoAction.SetCheckable(true)
	autoAction.SetChecked(app.cfg.AutoUpdate)
	autoAction.Triggered().Attach(func() {
		app.cfg.AutoUpdate = autoAction.Checked()
		app.cfg.save()
	})
	app.addAction(helpMenu, "&Sobre o BlocoJS", walk.Shortcut{},
		func() {
			walk.MsgBox(app.mw, "Sobre o BlocoJS",
				"BlocoJS "+appVersion+"\n\nPrograma de notas acessível, por Juliano Santos (Studio JS), "+
					"feito para usar só com o teclado e leitor de tela.\n\n"+
					"Suas notas ficam salvas automaticamente neste computador.",
				walk.MsgBoxOK|walk.MsgBoxIconInformation)
		})
}

func (app *App) showShortcuts() {
	text := "ATALHOS DO BLOCOJS:\n\n" +
		"Ctrl+N — nova nota\n" +
		"Ctrl+Alt+N — nova lista de tarefas\n" +
		"Enter — abrir a nota selecionada\n" +
		"Delete — mandar para a lixeira (na lixeira, apaga para sempre)\n" +
		"Ctrl+Alt+F — fixar ou desfixar\n" +
		"Ctrl+Alt+A — arquivar ou desarquivar\n" +
		"Ctrl+Alt+C — trocar a cor da nota\n" +
		"Ctrl+F — pesquisar notas\n" +
		"Ctrl+1 — tela de notas\n" +
		"Ctrl+2 — tela de arquivadas\n" +
		"Ctrl+3 — tela da lixeira\n" +
		"Ctrl+Shift+V ou F9 — ler a nota em voz alta e salvar em áudio (MP3, WAV ou OGG)\n" +
		"Ctrl+O — importar nota ou backup\n" +
		"Ctrl+E — exportar backup\n" +
		"Alt+R — menu Arquivo\n" +
		"Alt+T — menu Nota\n" +
		"Alt+X — menu Exibir\n" +
		"Alt+A — menu Ajuda (inclui verificar atualizações)\n" +
		"F1 — esta lista de atalhos\n\n" +
		"Na lista de tarefas, Enter num item cria o próximo item.\n" +
		"Na janela Voz, o Tab passa pelo texto, pela lista de vozes do Windows,\n" +
		"pela velocidade, pela tonalidade, pelo volume e pelos botões\n" +
		"Falar, Pausar, Parar e Salvar áudio.\n" +
		"As notas salvam sozinhas, sem precisar apertar nada."

	dlg, _ := walk.NewDialogWithFixedSize(app.mw)
	dlg.SetTitle("Atalhos do teclado")
	dlg.SetSize(walk.Size{Width: 540, Height: 540})
	layout := walk.NewVBoxLayout()
	dlg.SetLayout(layout)
	te, _ := walk.NewTextEditWithStyle(dlg,
		win.ES_AUTOVSCROLL|win.WS_VSCROLL|win.ES_READONLY)
	_ = te.Accessibility().SetName("Lista de atalhos do teclado")
	_ = te.SetText(strings.ReplaceAll(text, "\n", "\r\n"))
	te.SetTextSelection(0, 0)
	btn, _ := walk.NewPushButton(dlg)
	btn.SetText("&Fechar")
	_ = dlg.SetDefaultButton(btn)
	btn.Clicked().Attach(func() { dlg.Accept() })
	_ = te.SetFocus()
	dlg.Run()
}
