# Consultar os arquivos disponíveis

O servidor integrador usa a mesma chave de API e a instância da pessoa autenticada. Com a instância ligada, consulte o diretório da execução por uma das rotas da [especificação](openapi.yaml).

- `GET /api/instances/{id}/agents/{agent}/manifest` lista a pasta do agente sem repositório.
- `GET /api/instances/{id}/repos/{owner}/{name}/manifest` lista o clone. Inclua `agent` na consulta para listar a árvore de trabalho daquele agente.

As duas rotas aceitam o subdiretório relativo `dir`. O resultado `{"files":[{"path":"page.html","size":42}]}` traz caminhos relativos e tamanhos em bytes. A consulta aplica as exclusões e os limites de `/export` sem transferir o conteúdo dos arquivos. Ela não liga a instância nem cria diretórios. Uma origem ausente retorna 404 e uma instância parada retorna 409.

Consulte novamente após uma execução ou troca de origem. O manifesto não reserva nem congela o conteúdo. Para obter os arquivos, use `/export` e valide o resultado no momento do envio.

# Instruções por execução

`POST /api/instances/{id}/agents/{agent}/run` aceita `instructions` opcional, com até 32 KB de UTF-8 válido. O gateway envia o texto ao CLI antes do `prompt`, separado por uma linha em branco, somente naquela execução. O histórico e o stream guardam só o `prompt` original. Texto inválido retorna `400 invalid_instructions`.
