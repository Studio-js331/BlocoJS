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
| Ctrl+1 / Ctrl+2 / Ctrl+3 | Notas / Arquivadas / Lixeira |
| Ctrl+O | Importar nota ou backup |
| Ctrl+E | Exportar backup |
| Alt+R / Alt+T / Alt+X / Alt+A | Menus Arquivo / Nota / Exibir / Ajuda |
| F1 | Lista de atalhos dentro do programa |

Na lista de tarefas, apertar Enter num item cria o próximo item.

## Onde ficam as notas

Em `%APPDATA%\BlocoJS\notas.json`, salvas automaticamente.

## Como compilar

Requer Go 1.23+ e Python com Pillow (só para gerar o ícone).

```sh
python3 tools/make-icon.py
go run github.com/josephspurrier/goversioninfo/cmd/goversioninfo@latest versioninfo.json
GOOS=windows GOARCH=amd64 go build -ldflags="-H windowsgui -s -w" -o BlocoJS.exe .
```

## Licença

Uso livre para fins pessoais e educacionais. Feito com carinho para a
comunidade de pessoas cegas e com baixa visão.
