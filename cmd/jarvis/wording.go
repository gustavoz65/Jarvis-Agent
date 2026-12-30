package main

import (
	"fmt"
	"regexp"
	"strings"
)

// wording is how a tool is called in front of the user. The description that the tool carries is
// written for the model, in English.
type wording struct{ en, pt, about string }

// toolWords holds every tool of the program. A tool that is not here appears with its ID and its own
// description.
var toolWords = map[string]wording{
	"agent.delegate":        {"Delegate", "Delegar", "Divide um trabalho entre ajudantes, que fazem ao mesmo tempo e trazem o resultado"},
	"board.attach":          {"Attach to a card", "Anexar ao cartão", "Anexa um arquivo a um cartão do quadro"},
	"board.attach_url":      {"Attach from the web", "Anexar da internet", "Baixa um arquivo da internet e anexa a um cartão, até 10 MB"},
	"board.attachments":     {"Files of a card", "Anexos do cartão", "Lista, lê ou salva os arquivos de um cartão"},
	"board.block":           {"Block a card", "Travar cartão", "Para um cartão e diz o motivo"},
	"board.comment":         {"Comment on a card", "Comentar no cartão", "Deixa um comentário em um cartão"},
	"board.complete":        {"Complete a card", "Concluir cartão", "Marca um cartão como feito"},
	"board.create":          {"Create a card", "Criar cartão", "Põe um trabalho no quadro, para ele ou para você"},
	"board.heartbeat":       {"Report progress", "Dar notícia", "Conta como está indo um trabalho demorado"},
	"board.link":            {"Link cards", "Ligar cartões", "Faz um cartão esperar por outro, ou deixar de esperar"},
	"board.list":            {"Look at the board", "Ver quadro", "Lista os cartões do quadro, os mais importantes primeiro"},
	"board.request_changes": {"Ask for changes", "Pedir mudanças", "Devolve um cartão em revisão, com o que precisa mudar"},
	"board.request_review":  {"Ask for a review", "Pedir revisão", "Entrega um cartão pronto para outro revisar"},
	"board.show":            {"Open a card", "Abrir cartão", "Mostra um cartão: o pedido, o que ele espera, comentários, histórico e arquivos"},
	"board.unblock":         {"Unblock a card", "Destravar cartão", "Põe um cartão parado de volta ao trabalho"},
	"browser.cdp":           {"Command to the browser", "Comando ao navegador", "Manda um comando avançado ao navegador, como imitar um celular"},
	"browser.click":         {"Click", "Clicar", "Clica em algo da página aberta"},
	"browser.dialog":        {"Answer the page", "Responder à página", "Responde a uma janela de aviso da página"},
	"browser.extract":       {"Read the page", "Ler a página", "Lê de novo a página aberta, ou uma parte dela"},
	"browser.login":         {"Sign in", "Entrar com login", "Entra em um site com um login que você guardou, sem ver a senha"},
	"browser.look":          {"Look at the page", "Olhar a página", "Tira uma foto da página e responde sobre ela"},
	"browser.navigate":      {"Open a page", "Abrir página", "Abre uma página em um navegador de verdade"},
	"browser.script":        {"Script on the page", "Script na página", "Roda um script na página aberta"},
	"browser.type":          {"Type", "Digitar", "Preenche um campo da página aberta"},
	"code.run":              {"Run code", "Rodar código", "Roda um script de Python isolado, para contas e dados"},
	"computer.power_on":     {"Turn on the computer", "Ligar o computador", "Liga um computador pela rede e espera ele responder"},
	"computer.restart":      {"Restart the computer", "Reiniciar o computador", "Reinicia um computador; o que não foi salvo nele se perde"},
	"computer.shutdown":     {"Shut down the computer", "Desligar o computador", "Desliga um computador; o que não foi salvo nele se perde"},
	"computer.status":       {"Check the computer", "Consultar o computador", "Confere agora se um computador está ligado"},
	"connection.call":       {"Use a service", "Usar serviço", "Usa um serviço que você conectou"},
	"connection.tools":      {"Look at the services", "Ver serviços", "Mostra o que os serviços que você conectou sabem fazer"},
	"device.list":           {"Look at the devices", "Ver aparelhos", "Lista os seus computadores e aparelhos, e o que cada um faz"},
	"device.status":         {"Check a device", "Consultar aparelho", "Confere agora se um aparelho está ligado"},
	"device.turn_off":       {"Turn off", "Desligar", "Desliga um aparelho, como uma lâmpada ou uma tomada"},
	"device.turn_on":        {"Turn on", "Ligar", "Liga um aparelho, como uma lâmpada ou uma tomada"},
	"fs.list":               {"List files", "Listar arquivos", "Mostra o que há em uma pasta"},
	"fs.patch":              {"Change a file", "Alterar arquivo", "Troca um trecho de um arquivo"},
	"fs.read":               {"Read a file", "Ler arquivo", "Lê um arquivo de texto"},
	"fs.search":             {"Search the files", "Procurar nos arquivos", "Procura um texto dentro dos arquivos"},
	"fs.write":              {"Write a file", "Escrever arquivo", "Cria um arquivo de texto, ou troca o conteúdo inteiro"},
	"image.generate":        {"Create an image", "Criar imagem", "Cria uma imagem a partir de uma descrição"},
	"memory.manage":         {"Update the memory", "Atualizar memória", "Guarda, corrige ou esquece algo para as próximas conversas"},
	"memory.search":         {"Remember", "Lembrar", "Procura no que ele lembra de você"},
	"process.manage":        {"Processes", "Processos", "Acompanha os programas que ele deixou rodando"},
	"schedule.manage":       {"Schedule", "Agendar", "Cria, lista, pausa ou apaga o que ele vai fazer mais tarde ou de tempos em tempos"},
	"screen.act":            {"Use the screen", "Usar a tela", "Clica, digita ou aperta teclas em um programa do computador"},
	"screen.look":           {"Look at the screen", "Olhar a tela", "Vê as janelas abertas e o que há em uma delas"},
	"screen.open":           {"Open a program", "Abrir programa", "Abre um programa instalado no computador"},
	"session.search":        {"Search the conversations", "Procurar nas conversas", "Procura nas conversas anteriores"},
	"skill.list":            {"Look at the skills", "Ver skills", "Lista as skills e para que serve cada uma"},
	"skill.propose":         {"Propose a skill", "Propor skill", "Propõe uma skill nova ou uma mudança, que você aprova no jarvis skill"},
	"skill.view":            {"Open a skill", "Abrir skill", "Lê uma skill antes de seguir"},
	"speech.synthesize":     {"Record speech", "Gravar fala", "Transforma um texto em áudio"},
	"terminal.run":          {"Terminal", "Terminal", "Roda um comando no terminal, na pasta de trabalho"},
	"todo.update":           {"Plan", "Plano", "Mantém o plano de um trabalho de vários passos"},
	"tool_output.read":      {"Read the rest", "Ler o resto", "Lê o resto de um resultado que era longo demais"},
	"user.ask":              {"Question", "Pergunta", "Faz uma pergunta a você e espera a resposta"},
	"vision.analyze":        {"Look at an image", "Ver imagem", "Olha uma imagem e responde sobre ela"},
	"weather.now":           {"Weather", "Clima", "O tempo em uma cidade, agora e nos próximos dias"},
	"web.fetch":             {"Read a page", "Ler página", "Lê o texto de uma página da internet"},
	"web.search":            {"Search the web", "Buscar na web", "Procura na internet"},
}

// toolIDs finds a tool by the name the model calls it by, which has an underscore for the point.
var toolIDs = func() map[string]string {
	ids := make(map[string]string, 2*len(toolWords))
	for id := range toolWords {
		ids[id], ids[strings.ReplaceAll(id, ".", "_")] = id, id
	}
	return ids
}()

// toolName is what the user reads of a tool, from its ID or from the name the model calls it by.
func toolName(tool string) string {
	if w, ok := toolWords[toolIDs[tool]]; ok {
		return tr(w.en, w.pt)
	}
	return printable(tool)
}

// toolAbout says in a sentence what a tool does. described is what the tool says of itself.
func toolAbout(tool, described string) string {
	if w, ok := toolWords[toolIDs[tool]]; ok && portuguese {
		return w.about
	}
	first, _, _ := strings.Cut(described, ". ")
	return printable(strings.TrimSuffix(first, "."))
}

// changesOnly is the reason to ask when nothing else about the action calls for attention.
const changesOnly = "this action changes something"

// reasons are why an action waits for the user, as the policy and the tools write them.
var reasons = map[string]string{ //nolint:gosec // one of the sentences is about passwords
	changesOnly:                      "esta ação muda alguma coisa",
	"these arguments raise the risk": "este pedido é mais arriscado",
	"rule set by the user":           "você pediu para ele perguntar",

	"runs a command": "roda um comando",
	"scripts nested too deeply to be understood":                   "scripts dentro de scripts, difícil de conferir",
	"the command could not be parsed":                              "não deu para conferir este comando",
	"the name of the command is only known when it runs":           "o nome do comando só se sabe quando ele rodar",
	"runs a script that is only known when it runs":                "roda um script que só se conhece na hora",
	"asks for elevated privileges":                                 "pede poderes de administrador",
	"copies raw data":                                              "copia dados direto, byte a byte",
	"controls system services":                                     "mexe nos serviços do sistema",
	"changes permissions recursively":                              "muda as permissões de uma pasta inteira",
	"runs or redefines commands that cannot be checked beforehand": "roda ou redefine comandos que não dá para conferir antes",
	"stops processes":                                              "encerra programas que estão rodando",
	"schedules commands outside the agent's control":               "agenda comandos fora do controle do Jarvis",
	"opens a connection to another machine":                        "abre uma conexão com outra máquina",
	"sends data to another machine":                                "envia dados para outra máquina",
	"may change something outside the workspace":                   "pode mudar algo fora da pasta de trabalho",
	"controls Windows, or runs something that is not checked":      "mexe no Windows, ou roda algo que não foi conferido",
	"runs inline code that is not checked":                         "roda código que não foi conferido",
	"touches a file that usually holds credentials":                "mexe em um arquivo que costuma guardar senhas",
	"deletes a directory tree":                                     "apaga uma pasta com tudo dentro",
	"deletes a path that is only known when it runs":               "apaga um caminho que só se conhece na hora",
	"deletes the whole current directory":                          "apaga a pasta atual inteira",
	"deletes every file it finds":                                  "apaga todos os arquivos que achar",
	"overwrites a system file":                                     "troca um arquivo do sistema",
	"runs code downloaded or decoded on the fly":                   "roda código baixado ou decodificado na hora",
	"rewrites or deletes remote history":                           "reescreve ou apaga o histórico no servidor",
	"publishes commits":                                            "publica commits",
	"discards uncommitted work":                                    "descarta mudanças sem commit",
	"deletes untracked files":                                      "apaga arquivos que o git não acompanha",
	"may discard uncommitted work":                                 "pode descartar mudanças sem commit",
	"deletes work kept in git":                                     "apaga trabalho guardado no git",
	"changes the git configuration":                                "muda a configuração do git",
	"types into a running process":                                 "escreve em um programa que está rodando",

	"a picture of the page is sent as it is to the service of the model":   "a foto da página vai como está para o serviço do modelo",
	"a picture of the window is sent as it is to the service of the model": "a foto da janela vai como está para o serviço do modelo",
	"accept a dialog of the page":                                          "aceita um aviso da página",
	"the script may change things through the tools":                       "o script pode mudar coisas pelas ferramentas",
	"the service says that this may erase or replace something":            "o serviço avisa que isto pode apagar ou trocar algo",
}

// quoted is a name that the page or the program gave, as the tools write it. It stays as it is.
const quoted = `("(?:[^"\\]|\\.)*")`

// variable are the reasons that name something.
var variable = []struct {
	en *regexp.Regexp
	pt string
}{
	{regexp.MustCompile(`^accept the dialog of the page: ` + quoted + `$`), "aceita o aviso da página: %s"},
	{regexp.MustCompile(`^run a script in the page of (\S+)$`), "roda um script na página de %s"},
	{regexp.MustCompile(`^send (\S+) to the page of (\S+)$`), "envia %s para a página de %s"},
	{regexp.MustCompile(`^log in with the saved login ` + quoted + `, on the site it was saved for$`), "entra com o login guardado %s, no site para o qual ele foi guardado"},
	{regexp.MustCompile(`^the picture is sent as it is to the service of the model \(([^()]*)\)$`), "a imagem vai como está para o serviço do modelo (%s)"},
	{regexp.MustCompile(`^(click|type into and submit|type into) (e\d+)$`), "%s em %s"},
	{regexp.MustCompile(`^(click|type into and submit|type into) ([^"]* )` + quoted + ` on (\S+)$`), "%s em %s%s, em %s"},
	{regexp.MustCompile(`^press (\S+)$`), "aperta %s"},
	{regexp.MustCompile(`^press (\S+) in ` + quoted + ` (\([^()]*\))$`), "aperta %s em %s %s"},
	{regexp.MustCompile(`^press (\S+) on ([^"]* )?` + quoted + ` in ` + quoted + ` (\([^()]*\))$`), "aperta %s em %s%s, em %s %s"},
	{regexp.MustCompile(`^(click|double click|right click|type the text|scroll up|scroll down|show) in ` + quoted + ` (\([^()]*\))$`), "%s em %s %s"},
	{regexp.MustCompile(`^(click|double click|right click|type the text|scroll up|scroll down|show) on ([^"]* )?` + quoted + ` in ` + quoted + ` (\([^()]*\))$`), "%s em %s%s, em %s %s"},
}

// words are what the variable reasons are made of.
var words = map[string]string{
	"click": "clica", "double click": "clica duas vezes", "right click": "clica com o botão direito", "type into": "digita", "type into and submit": "digita e envia",
	"type the text": "digita o texto", "scroll up": "rola para cima", "scroll down": "rola para baixo", "show": "traz a janela para a frente",
	// kinds of elements, of pages and of Windows
	"button": "botão", "checkbox": "caixa de marcar", "checkbox field": "caixa de marcar", "list to choose from": "lista", "select": "lista", "combobox": "lista",
	"field": "campo", "text field": "campo", "email field": "campo", "number field": "campo", "search field": "campo", "textbox": "campo", "searchbox": "campo",
	"option": "opção", "radio": "opção", "radio field": "opção", "menu item": "item do menu", "menuitem": "item do menu", "tab": "aba", "slider": "controle", "text": "texto",
	"tree item": "item", "row": "linha", "column": "coluna", "part": "parte", "picture": "figura", "document": "documento",
}

// translate says in Portuguese why an action waits. A reason that is not known stays as it came, since
// the user decides by it.
func translate(reason string) string {
	if !portuguese {
		return reason
	}
	if pt, ok := reasons[reason]; ok {
		return pt
	}
	for _, v := range variable {
		m := v.en.FindStringSubmatch(reason)
		if m == nil {
			continue
		}
		said := make([]any, len(m)-1)
		for i, part := range m[1:] {
			said[i] = part
			if pt, ok := words[strings.TrimSuffix(part, " ")]; ok {
				said[i] = pt + part[len(strings.TrimSuffix(part, " ")):]
			}
		}
		return fmt.Sprintf(v.pt, said...)
	}
	return reason
}
