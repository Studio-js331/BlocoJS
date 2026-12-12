# BlocoJS

Programa de notas acessível para Windows, feito para usar **só com o
teclado e leitor de tela** (NVDA, JAWS). Interface em português.

Criado por Juliano Santos (Studio JS).

## O que ele faz

- Notas coloridas (9 cores), fixar no topo, arquivar e lixeira
- Listas de tarefas com caixinhas de marcar
- Pesquisa rápida nas notas (ignora acentos)
- Salvamento automático — não precisa apertar nada
- Importar nota `.txt`/`.md` e exportar/importar backup `.json`
- **Voz**: ler a nota (ou qualquer texto colado) em voz alta com as vozes
  instaladas no Windows, escolhendo voz, velocidade, tonalidade e volume,
  e salvar a leitura em áudio **MP3**, **WAV** ou **OGG**
  (menu **Nota → Ler em voz**, ou Ctrl+Shift+V / F9)
- Atualização automática pelo GitHub:
  menu **Ajuda → Verificar atualizações** (e ele também verifica sozinho ao abrir)

## Como instalar

Baixe o **BlocoJS-Setup.exe** na página de versões (Releases) aqui do
GitHub e execute. A instalação é só para o seu usuário e não precisa de
senha de administrador. O instalador pode ser usado todo pelo teclado:
Tab para navegar e Alt+A para Avançar.

## Atalhos do teclado

| Atalho | O que faz |
| --- | --- |
| Ctrl+N | Nova nota |
| Ctrl+Alt+N | Nova lista de tarefas |
| Enter | Abrir a nota selecionada |
| Delete | Mandar para a lixeira (na lixeira, apaga para sempre) |
| Ctrl+Alt+F | Fixar ou desfixar |
| Ctrl+Alt+A | Arquivar ou desarquivar |
| Ctrl+Alt+C | Trocar a cor da nota |
| Ctrl+F | Pesquisar notas |
| Ctrl+Shift+V ou F9 | Ler a nota em voz alta e salvar em áudio |
| Ctrl+1 / Ctrl+2 / Ctrl+3 | Notas / Arquivadas / Lixeira |
| Ctrl+O | Importar nota ou backup |
| Ctrl+E | Exportar backup |
| Alt+R / Alt+T / Alt+X / Alt+A | Menus Arquivo / Nota / Exibir / Ajuda |
| F1 | Lista de atalhos dentro do programa |

Na lista de tarefas, apertar Enter num item cria o próximo item.

Na janela **Voz**, o Tab passa nesta ordem: o campo de texto (já vem com a
nota, mas dá para escrever ou colar outro texto), a lista com todas as
vozes instaladas no Windows, a velocidade (de -10 a 10, 0 é o normal), a
tonalidade (de -10, mais grave, a 10, mais aguda), o volume (de 0 a 100) e
os botões **Falar**, **Pausar/Continuar**, **Parar**, **Salvar áudio** e
**Fechar**. A voz e os ajustes escolhidos ficam guardados para a próxima
vez. Algumas vozes podem ignorar o ajuste de tonalidade.

## Onde ficam as notas

Em `%APPDATA%\BlocoJS\notas.json`, salvas automaticamente.

## Como compilar

Requer Go 1.23+ e Python com Pillow (só para gerar o ícone).

O arquivo `tools/ffmpeg.exe.gz` (conversor usado para salvar MP3/OGG) não
fica no repositório por ser grande; coloque um `ffmpeg.exe` de Windows
compactado com gzip nesse caminho antes de compilar.

```sh
python3 tools/make-icon.py
go run github.com/josephspurrier/goversioninfo/cmd/goversioninfo@latest versioninfo.json
GOOS=windows GOARCH=amd64 go build -ldflags="-H windowsgui -s -w" -o BlocoJS.exe .
```

## Licença

Uso livre para fins pessoais e educacionais. Feito com carinho para a
comunidade de pessoas cegas e com baixa visão.
