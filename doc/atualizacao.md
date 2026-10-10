# 🔄 Esquema de Atualização do BuscaTextual

Este documento explica em detalhes a arquitetura e o funcionamento do mecanismo de atualização automática do **BuscaTextual**, cobrindo desde o controle de versão com `build.json`, a publicação no GitHub, até a técnica de substituição do binário em tempo de execução (*hot swap*) no Windows.

---

## 📑 Sumário

1. [Visão Geral e Fluxo Arquitetural](#1-visão-geral-e-fluxo-arquitetural)
2. [O Arquivo `build.json` e Numeração de Build](#2-o-arquivo-buildjson-e-numeração-de-build)
3. [Automação de Build e Injeção de Versão no Binário](#3-automação-de-build-e-injeção-de-versão-no-binário)
4. [Publicação no GitHub: Commit, Push e Release](#4-publicação-no-github-commit-push-e-release)
5. [Como a Aplicação Verifica Atualizações](#5-como-a-aplicação-verifica-atualizações)
6. [Substituição em Tempo de Execução no Windows (*Hot Swap*)](#6-substituição-em-tempo-de-execução-no-windows-hot-swap)
7. [Reinicialização e Limpeza do Binário Antigo](#7-reinicialização-e-limpeza-do-binário-antigo)
8. [Guia Prático para o Desenvolvedor](#8-guia-prático-para-o-desenvolvedor)

---

## 1. Visão Geral e Fluxo Arquitetural

O sistema de atualização foi projetado para ser **autocontido, confiável e não depender de instaladores externos**. O próprio executável `.exe` é capaz de consultar novidades, baixar a nova versão e substituir a si mesmo mesmo estando em execução no Windows.

```mermaid
flowchart TD
    subgraph Dev["1. Ambiente de Desenvolvimento / Build"]
        A["build.bat"] -->|"PowerShell incrementa"| B["build.json (ex: build 58)"]
        B -->|"go build -ldflags"| C["buscatextual.exe compilado com BuildVersion"]
        C --> D["generate_release_notes.py --publish"]
        D -->|"git commit & git push"| E["GitHub Repo (commits & build.json)"]
        D -->|"gh release create / upload"| F["GitHub Releases (buscatextual.exe)"]
    end

    subgraph Client["2. Cliente em Execução (BuscaTextual)"]
        G["Menu CLI -> Opção 6 (Checar Atualizações)"] --> H["checkUpdate()"]
        H -->|"GET com timestamp anti-cache"| E
        H -->|"GET /releases/latest"| F
        H --> I{"remoteBuild > localBuild?"}
        I -- Não --> J["Informa que está atualizado"]
        I -- Sim --> K["Solicita confirmação do usuário (s/N)"]
        K -- Sim --> L["downloadAndUpdate()"]
        
        subgraph HotSwap["3. Mecanismo de Troca no Windows"]
            L --> M["Baixa novo binário como: buscatextual.exe.new"]
            M --> N["Renomeia executável atual: buscatextual.exe -> buscatextual.exe.old"]
            N --> O["Renomeia novo executável: buscatextual.exe.new -> buscatextual.exe"]
            O --> P["Inicia novo processo: exec.Command(buscatextual.exe)"]
            P --> Q["os.Exit(0) fecha o processo antigo"]
        end

        subgraph Cleanup["4. Próxima Inicialização"]
            P -.-> R["Novo processo inicia"]
            R --> S["cleanupOldBinary() apaga buscatextual.exe.old"]
        end
    end
```

---

## 2. O Arquivo `build.json` e Numeração de Build

O arquivo [`build.json`](file:///d:/Users/Admin/PycharmProjects/pythonProject/buscatextual/build.json) fica na raiz do projeto e atua como a **fonte canônica do número de build incremental** e da data/hora de compilação.

### Estrutura do arquivo
```json
{
    "build": 57,
    "date": "2026-09-30 15:21:13"
}
```

- **`build`**: Inteiro sequencial estritamente crescente (1, 2, 3... 57, 58).
- **`date`**: Timestamp formatado no momento do build (`yyyy-MM-dd HH:mm:ss`).

---

## 3. Automação de Build e Injeção de Versão no Binário

No script [`build.bat`](file:///d:/Users/Admin/PycharmProjects/pythonProject/buscatextual/build.bat), o incremento do build e a compilação ocorrem de forma 100% automatizada:

1. **Incremento do Contador (PowerShell inline)**:
   ```bat
   for /f %%i in ('powershell -NoProfile -Command "$file='%ROOT%build.json'; if (-not (Test-Path $file)) { [System.IO.File]::WriteAllText($file, '{\"build\": 0}', (New-Object System.Text.UTF8Encoding($false))) }; $data = Get-Content $file -Raw | ConvertFrom-Json; $data.build++; $data | Add-Member -Force -MemberType NoteProperty -Name 'date' -Value (Get-Date -Format 'yyyy-MM-dd HH:mm:ss'); [System.IO.File]::WriteAllText($file, ($data | ConvertTo-Json -Depth 2), (New-Object System.Text.UTF8Encoding($false))); Write-Output $data.build"') do set BUILD_NUM=%%i
   ```
   - O PowerShell lê o arquivo `build.json`.
   - Incrementa o valor numérico (`$data.build++`).
   - Registra a data/hora atual.
   - Salva novamente em UTF-8 sem BOM (evitando bytes extras indesejados).
   - Exporta o valor para a variável de ambiente `%BUILD_NUM%`.

2. **Injeção do Build no Binário Go via `-ldflags`**:
   No arquivo [`main.go`](file:///d:/Users/Admin/PycharmProjects/pythonProject/buscatextual/main.go), existe a variável global:
   ```go
   var BuildVersion string = "dev"
   ```
   Durante a compilação, o `build.bat` injeta o número do build diretamente nessa variável sem alterar o código-fonte:
   ```bat
   go build -ldflags "-X main.BuildVersion=%BUILD_NUM%" -o buscatextual.exe .
   ```
   Dessa forma, o binário final já nasce sabendo seu próprio número de build (`localBuild = getLocalBuildNumber()`).

---

## 4. Publicação no GitHub: Commit, Push e Release

Para que os clientes identifiquem a nova versão, o `build.json` e o executável precisam chegar ao repositório remoto e à área de Releases do GitHub.

Isso é orquestrado pelo script [`generate_release_notes.py`](file:///d:/Users/Admin/PycharmProjects/pythonProject/buscatextual/generate_release_notes.py) acionado pela opção `[3]` ou `[4]` do `build.bat`:

### 1. Commit Automático dos Arquivos de Release
Antes de qualquer envio, a função `commit_pending_release_files(build_num)` verifica se `build.json` ou `buscatextual.exe` foram modificados:
```python
files_to_check = ["build.json", "buscatextual.exe"]
subprocess.run(["git", "add"] + files_to_check)
commit_msg = f"chore(release): bump build {build_num}"
subprocess.run(["git", "commit", "-m", commit_msg])
```

### 2. Git Push para o Repositório Remoto
A função `push_git_commits()` envia os commits para o GitHub:
```python
subprocess.run(["git", "push"])
```
Se a branch atual ainda não possuir upstream configurado, ela executa automaticamente:
```python
subprocess.run(["git", "push", "-u", "origin", current_branch])
```
> [!IMPORTANT]
> Com esse push, o arquivo `build.json` passa a ficar disponível publicamente no GitHub no branch `master` / `main`.

### 3. Publicação da Release via GitHub CLI (`gh`)
A função `publish_github_release()`:
1. Gera ou atualiza a tag (ex: `Build-58`).
2. Anexa o executável `buscatextual.exe` como asset da Release com a flag `--clobber` (para sobrescrever se já existir).
3. Mantém o histórico limpo através de `cleanup_old_releases(keep=3)`, retendo apenas as releases mais recentes para economizar espaço e evitar poluição visual.

---

## 5. Como a Aplicação Verifica Atualizações

Quando o usuário seleciona a opção **6 - Checar Atualizações no GitHub** no menu do CLI (ou via rotinas de verificação), a função `checkUpdate()` em [`main.go`](file:///d:/Users/Admin/PycharmProjects/pythonProject/buscatextual/main.go#L318) entra em ação:

### 1. Evitando Cache de CDN e Navegadores
Para garantir que o cliente sempre obtenha a versão mais recente e não uma resposta em cache de proxy ou do GitHub Raw CDN:
- É gerado um parâmetro de consulta com o timestamp Epoch atual: `?t=1727724073`.
- São adicionados os headers HTTP:
  ```go
  req.Header.Set("Cache-Control", "no-cache")
  req.Header.Set("Pragma", "no-cache")
  ```

### 2. Consulta com Fallback
A aplicação tenta consultar as seguintes URLs do raw do repositório:
```go
urls := []string{
    "https://raw.githubusercontent.com/vagnervrds/buscatextual/master/build.json?t=" + timestamp,
    "https://raw.githubusercontent.com/vagnervrds/buscatextual/main/build.json?t=" + timestamp,
}
```
Ao obter a resposta:
- Remove o BOM UTF-8 (`0xEF, 0xBB, 0xBF`) caso o arquivo tenha sido salvo com ele.
- Faz o unmarshal no struct:
  ```go
  type RemoteBuildInfo struct {
      Build int `json:"build"`
  }
  ```

### 3. Consulta à API de Releases
Como redundância de segurança, a aplicação também consulta:
```text
https://api.github.com/repos/vagnervrds/buscatextual/releases/latest
```
Ela extrai a tag da release (ex: `Build-58`), obtém o número via `parseBuildFromTag()` e define `maxRemote = max(maxRemote, relBuild)`.

### 4. Comparação de Versões
```go
localBuild := getLocalBuildNumber() // Converte BuildVersion string para int
if maxRemote > localBuild {
    return true, maxRemote, nil
}
```

---

## 6. Substituição em Tempo de Execução no Windows (*Hot Swap*)

### O Problema do Windows (*File Locking*)
No sistema operacional Windows, um arquivo executável (`.exe`) que está em execução é bloqueado pelo kernel (`ERROR_SHARING_VIOLATION` / `Access is denied`). **Não é possível sobrescrever ou deletar um binário enquanto ele está rodando.**

### A Solução: *Rename Trick*
Embora o Windows proíba apagar ou sobrescrever um arquivo em execução, **ele permite que o arquivo seja renomeado dentro do mesmo volume de disco**.

A função `downloadAndUpdate()` em [`main.go`](file:///d:/Users/Admin/PycharmProjects/pythonProject/buscatextual/main.go#L421) aproveita essa característica realizando o seguinte passo a passo:

```
Passo 1 (Download):
  GitHub Release  ──>  buscatextual.exe.new (arquivo temporário)

Passo 2 (Limpeza de resquício antigo):
  Remove buscatextual.exe.old se já existir de uma execução anterior

Passo 3 (Deslocamento do processo atual):
  buscatextual.exe (em execução) ──[os.Rename]──> buscatextual.exe.old
  *O Windows permite renomear o executável ativo! O processo continua rodando normalmente.*

Passo 4 (Posicionamento do novo binário):
  buscatextual.exe.new ───────────[os.Rename]──> buscatextual.exe

Passo 5 (Rollback em caso de erro):
  Se o Passo 4 falhar por qualquer motivo, o sistema desfaz o Passo 3:
  buscatextual.exe.old ───────────[os.Rename]──> buscatextual.exe
```

### Barra de Progresso no Download
O download é acompanhado pelo tipo `progressWriter`, que intercepta os bytes recebidos do stream HTTP (`io.TeeReader`) e atualiza o console em tempo real com porcentagem e total de bytes:
```text
Baixando atualizacao: 45% (5355520 / 11901952 bytes)...
```

---

## 7. Reinicialização e Limpeza do Binário Antigo

Após a troca bem-sucedida dos arquivos no disco:

### 1. Inicialização do Novo Processo
O processo atual invoca uma nova instância de si mesmo a partir do caminho agora atualizado:
```go
cmd := exec.Command(execPath)
cmd.Stdout = os.Stdout
cmd.Stderr = os.Stderr
cmd.Stdin = os.Stdin
_ = cmd.Start() // Inicia de forma assíncrona
```

### 2. Término do Processo Antigo
O processo antigo imediatamente chama:
```go
os.Exit(0)
```
Isso libera a trava do arquivo antigo (`buscatextual.exe.old`) no sistema operacional.

### 3. Limpeza Automática na Inicialização
Logo no início da execução de qualquer instância do BuscaTextual, a função [`cleanupOldBinary()`](file:///d:/Users/Admin/PycharmProjects/pythonProject/buscatextual/main.go#L276) é chamada:
```go
func cleanupOldBinary() {
    execPath, err := os.Executable()
    if err != nil {
        return
    }
    oldPath := execPath + ".old"
    if _, err := os.Stat(oldPath); err == nil {
        _ = os.Remove(oldPath)
    }
}
```
Como o processo antigo já foi finalizado, o Windows permite a exclusão imediata de `buscatextual.exe.old`, deixando a pasta limpa sem arquivos residuais.

---

## 8. Guia Prático para o Desenvolvedor

### Como lançar uma nova versão:
1. Abra o terminal na pasta do projeto e execute:
   ```cmd
   build.bat
   ```
2. Escolha uma das opções:
   - **`[4] Fazer Ambos`** *(Recomendado)*: Incrementa o contador em `build.json`, compila o `buscatextual.exe`, gera as notas de release via IA/Git, faz `git push` e cria a Release no GitHub.
   - **`[1] Apenas Gerar Build`**: Apenas compila localmente para testes sem publicar no GitHub.
   - **`[3] Publicar Release no GitHub`**: Faz o `git push` e publica a release dos arquivos já compilados.

### Como o usuário final atualiza:
1. Ao abrir o `buscatextual.exe`, selecione a opção:
   ```text
   6 - Checar Atualizacoes no GitHub
   ```
2. O sistema informará a versão local e a versão remota:
   ```text
   Versao/Build Local: 57 (build 57)
   Versao/Build no GitHub: 58
   URL do Executavel (.exe): https://github.com/vagnervrds/buscatextual/releases/latest/download/buscatextual.exe

   [!] Nova versao disponivel!
   Deseja baixar e atualizar o aplicativo agora? (s/N): s
   ```
3. Digite `s`. O aplicativo baixa o binário, faz o *hot-swap*, reinicia sozinho já na nova versão e remove os arquivos temporários automaticamente.
