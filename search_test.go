package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunSearchWithBinariesAndLongLines(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "buscatextual_search_test_*")
	if err != nil {
		t.Fatalf("Erro ao criar temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	// 1. Arquivo de texto comum com termo no conteudo
	textFilePath := filepath.Join(tempDir, "documento.txt")
	if err := os.WriteFile(textFilePath, []byte("Linha 1: introducao\nLinha 2: termo_secreto_busca aqui\nLinha 3: fim"), 0644); err != nil {
		t.Fatalf("Erro ao escrever arquivo de texto: %v", err)
	}

	// 2. Arquivo binario com byte nulo
	binFilePath := filepath.Join(tempDir, "arquivo_termo_secreto_busca.bin")
	binContent := append([]byte{0x00, 0x01, 0x02, 0xFF}, []byte("termo_secreto_busca")...)
	if err := os.WriteFile(binFilePath, binContent, 0644); err != nil {
		t.Fatalf("Erro ao escrever arquivo binario: %v", err)
	}

	// 3. Arquivo com linha muito longa (> 2MB)
	longLinePath := filepath.Join(tempDir, "longline.txt")
	longContent := strings.Repeat("A", 2*1024*1024) + " termo_secreto_busca " + strings.Repeat("B", 100) + "\n"
	if err := os.WriteFile(longLinePath, []byte(longContent), 0644); err != nil {
		t.Fatalf("Erro ao escrever arquivo de linha longa: %v", err)
	}

	// 4. Criacao de 30 arquivos dummy para testar concorrencia
	for i := 0; i < 30; i++ {
		p := filepath.Join(tempDir, fmt.Sprintf("extra_%d.log", i))
		_ = os.WriteFile(p, []byte(fmt.Sprintf("conteudo %d sem nada relevante\n", i)), 0644)
	}

	// Executa busca no disco (ModeBoth)
	config := SearchConfig{
		BaseDir:      tempDir,
		Mode:         ModeBoth,
		Terms:        []string{"termo_secreto_busca"},
		ReportFormat: "csv",
		MatchingMode: "ampla",
	}

	result, err := runSearch(config)
	if err != nil {
		t.Fatalf("runSearch falhou: %v", err)
	}

	if result.ScannedFiles < 33 {
		t.Errorf("Esperava pelo menos 33 arquivos analisados, obteve %d", result.ScannedFiles)
	}

	// Deve encontrar:
	// - documento.txt (conteudo)
	// - arquivo_termo_secreto_busca.bin (nome, ignorando conteudo por ser binario)
	// - longline.txt (conteudo na linha longa)
	var foundText, foundBinName, foundLongLine bool
	for _, m := range result.Matches {
		if strings.HasSuffix(m.Path, "documento.txt") && m.Kind == "conteudo" {
			foundText = true
		}
		if strings.HasSuffix(m.Path, "arquivo_termo_secreto_busca.bin") && m.Kind == "nome" {
			foundBinName = true
		}
		if strings.HasSuffix(m.Path, "longline.txt") && m.Kind == "conteudo" {
			foundLongLine = true
		}
	}

	if !foundText {
		t.Errorf("Nao encontrou documento.txt no conteudo")
	}
	if !foundBinName {
		t.Errorf("Nao encontrou correspondencia de nome em arquivo binario")
	}
	if !foundLongLine {
		t.Errorf("Nao encontrou correspondencia em linha longa sem quebrar o parser")
	}

	// Limpa arquivo de relatorio gerado
	if result.ReportPath != "" {
		_ = os.Remove(result.ReportPath)
	}
}

func TestCalculateWorkerCountWithDiskBenchmark(t *testing.T) {
	// Testa quando nao ha benchmark
	w1 := calculateWorkerCount(ModeContent, "C:\\teste_pasta")
	if w1 <= 0 {
		t.Errorf("Worker count deve ser positivo, obteve %d", w1)
	}

	w2 := calculateWorkerCount(ModeName, "C:\\teste_pasta")
	if w2 <= 0 {
		t.Errorf("Worker count deve ser positivo, obteve %d", w2)
	}
}

func TestRunSearchStressDeadlockImmunity(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "buscatextual_stress_*")
	if err != nil {
		t.Fatalf("Erro ao criar temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	// Cria 100 arquivos em multiplos subdiretorios
	for dirIdx := 0; dirIdx < 5; dirIdx++ {
		sub := filepath.Join(tempDir, fmt.Sprintf("subdir_%d", dirIdx))
		_ = os.MkdirAll(sub, 0755)
		for fIdx := 0; fIdx < 20; fIdx++ {
			filePath := filepath.Join(sub, fmt.Sprintf("file_%d.txt", fIdx))
			content := fmt.Sprintf("Linha teste no arquivo %d\n", fIdx)
			if fIdx == 10 {
				content += "alvo_especifico_stress\n"
			}
			_ = os.WriteFile(filePath, []byte(content), 0644)
		}
	}

	config := SearchConfig{
		BaseDir:      tempDir,
		Mode:         ModeBoth,
		Terms:        []string{"alvo_especifico_stress"},
		ReportFormat: "json",
		MatchingMode: "ampla",
	}

	result, err := runSearch(config)
	if err != nil {
		t.Fatalf("runSearch falhou no teste de estresse: %v", err)
	}

	if len(result.Matches) != 5 {
		t.Errorf("Esperava 5 ocorrencias encontradas, obteve %d", len(result.Matches))
	}

	if result.ReportPath != "" {
		_ = os.Remove(result.ReportPath)
	}
}

func TestParseSearchTerms(t *testing.T) {
	// 1. Modo Frase Inteira (splitWords = false)
	termsFalse := parseSearchTerms("orcamento carlos; relatorio financeiro", false)
	if len(termsFalse) != 2 {
		t.Fatalf("Esperava 2 termos com splitWords=false, obteve %d", len(termsFalse))
	}
	if termsFalse[0] != "orcamento carlos" || termsFalse[1] != "relatorio financeiro" {
		t.Errorf("Termos inesperados com splitWords=false: %v", termsFalse)
	}

	// 2. Modo Palavras Avulsas (splitWords = true)
	termsTrue := parseSearchTerms("orcamento carlos; relatorio financeiro", true)
	if len(termsTrue) != 4 {
		t.Fatalf("Esperava 4 termos com splitWords=true, obteve %d (%v)", len(termsTrue), termsTrue)
	}
	expected := []string{"orcamento", "carlos", "relatorio", "financeiro"}
	for i, exp := range expected {
		if termsTrue[i] != exp {
			t.Errorf("Indice %d: esperava %q, obteve %q", i, exp, termsTrue[i])
		}
	}

	// 3. String com espacos extras e delimitadores
	termsExtra := parseSearchTerms("  um   dois ;  tres   quatro  ", true)
	if len(termsExtra) != 4 || termsExtra[0] != "um" || termsExtra[1] != "dois" || termsExtra[2] != "tres" || termsExtra[3] != "quatro" {
		t.Errorf("Resultado inesperado com espacos extras: %v", termsExtra)
	}

	// 4. String vazia
	termsEmpty := parseSearchTerms("   ", true)
	if len(termsEmpty) != 0 {
		t.Errorf("Esperava lista vazia para espacos em branco, obteve: %v", termsEmpty)
	}
}

func TestPostSearchMenu(t *testing.T) {
	// Teste: opcao 6 deve voltar ao menu principal (retornar true)
	r1 := bufio.NewReader(strings.NewReader("6\n"))
	if got := postSearchMenu(r1, "", nil); got != true {
		t.Errorf("Opcao 6 esperava true, obteve %v", got)
	}

	// Teste: opcao 7 deve sair (retornar false)
	r2 := bufio.NewReader(strings.NewReader("7\n"))
	if got := postSearchMenu(r2, "", nil); got != false {
		t.Errorf("Opcao 7 esperava false, obteve %v", got)
	}

	// Teste: opcao 5 (Fazer uma nova busca) -> opcao 3 (Voltar) -> opcao 6 (Voltar ao menu principal)
	r3 := bufio.NewReader(strings.NewReader("5\n3\n6\n"))
	if got := postSearchMenu(r3, "", nil); got != true {
		t.Errorf("Opcao 5->3->6 esperava true, obteve %v", got)
	}
}

func TestPromptTargetType(t *testing.T) {
	// Enter vazio -> padrao TargetFiles
	r1 := bufio.NewReader(strings.NewReader("\n"))
	if got := promptTargetType(r1); got != TargetFiles {
		t.Errorf("Esperava TargetFiles com enter vazio, obteve %v", got)
	}

	// '1' -> TargetFiles
	r2 := bufio.NewReader(strings.NewReader("1\n"))
	if got := promptTargetType(r2); got != TargetFiles {
		t.Errorf("Esperava TargetFiles com opcao 1, obteve %v", got)
	}

	// '2' -> TargetDirectories
	r3 := bufio.NewReader(strings.NewReader("2\n"))
	if got := promptTargetType(r3); got != TargetDirectories {
		t.Errorf("Esperava TargetDirectories com opcao 2, obteve %v", got)
	}
}

func TestTargetDirectoriesOptimization(t *testing.T) {
	tempDir := t.TempDir()

	// Pasta 1: o proprio nome da pasta da match no termo "financeiro"
	dirFinanceiro := filepath.Join(tempDir, "pasta_financeiro")
	if err := os.MkdirAll(dirFinanceiro, 0755); err != nil {
		t.Fatalf("Erro ao criar pasta: %v", err)
	}
	// Cria 10 arquivos dentro de pasta_financeiro
	for i := 0; i < 10; i++ {
		p := filepath.Join(dirFinanceiro, fmt.Sprintf("arquivo_%d.txt", i))
		_ = os.WriteFile(p, []byte("conteudo comum"), 0644)
	}

	// Pasta 2: nome nao da match, mas 5 arquivos dentro dao match pelo conteudo no termo "financeiro"
	dirContabilidade := filepath.Join(tempDir, "pasta_contabilidade")
	if err := os.MkdirAll(dirContabilidade, 0755); err != nil {
		t.Fatalf("Erro ao criar pasta: %v", err)
	}
	for i := 0; i < 5; i++ {
		p := filepath.Join(dirContabilidade, fmt.Sprintf("doc_%d.txt", i))
		_ = os.WriteFile(p, []byte("dados financeiro aqui"), 0644)
	}
	// Mais 5 arquivos sem o termo
	for i := 5; i < 10; i++ {
		p := filepath.Join(dirContabilidade, fmt.Sprintf("doc_%d.txt", i))
		_ = os.WriteFile(p, []byte("sem termo nenhum"), 0644)
	}

	// Executa busca com TargetDirectories
	config := SearchConfig{
		BaseDir:      tempDir,
		Mode:         ModeBoth,
		Terms:        []string{"financeiro"},
		TargetType:   TargetDirectories,
		ReportFormat: "csv",
		MatchingMode: "ampla",
	}

	result, err := runSearch(config)
	if err != nil {
		t.Fatalf("runSearch falhou: %v", err)
	}

	// Espera exatamente 2 pastas encontradas (pasta_financeiro e pasta_contabilidade), e nenhum arquivo avulso
	if len(result.Matches) != 2 {
		t.Fatalf("Esperava exatamente 2 pastas encontradas, obteve %d: %v", len(result.Matches), result.Matches)
	}

	for _, m := range result.Matches {
		if m.Kind != "diretorio" {
			t.Errorf("Esperava tipo 'diretorio', obteve %q em %s", m.Kind, m.Path)
		}
		if m.Path != dirFinanceiro && m.Path != dirContabilidade {
			t.Errorf("Caminho inesperado: %s", m.Path)
		}
	}
}


