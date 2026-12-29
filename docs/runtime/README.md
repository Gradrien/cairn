# Le runtime Cairn

Un runtime d'agents sans écran : une application lui soumet une demande par HTTP, il en fait un job durable, fait
tourner un agent dans des limites fixées, et rend un résultat JSON conforme au contrat demandé.

Il vit dans le même binaire que la TUI, sans en dépendre : il n'a besoin ni de projet, ni de herdr, ni de terminal.

| Document | Contenu |
|---|---|
| [01-audit.md](01-audit.md) | ce qu'est Cairn aujourd'hui (commit `7971d15`) |
| [02-gap-analysis.md](02-gap-analysis.md) | existant, besoin, écart ; le contrat Odyssey point par point |
| [03-architecture.md](03-architecture.md) | l'architecture cible, les cycles de vie, ce qui est contesté dans la vision |
| [04-migration.md](04-migration.md) | l'ordre des étapes, par dépendances |
| [deploiement.md](deploiement.md) | l'installer sur un serveur, à côté d'une application |
| [decisions.md](decisions.md) | les décisions et ce qui les ferait changer |

## Essayer

```bash
cairn runtime init
```

```bash
cp -r examples/odyssey/agents examples/odyssey/contracts ~/.cairn/runtime/
```

Déclarer un modèle nommé `default` dans `~/.cairn/runtime/config.json` :

```json
"models": {
  "default": { "provider": "openai", "model": "qwen3", "base_url": "http://127.0.0.1:11434/v1" }
}
```

```bash
cairn runtime serve
```

Dans un autre terminal :

```bash
cairn job submit examples/odyssey/request.json --wait
```

`cairn job get|events|cancel|list|capabilities` font le reste. Soumettre deux fois le même fichier rend le même job :
pour en lancer un autre, changer `request_id`.

## Configurer

**Modèles** (`models` dans `config.json`)

| Champ | Rôle |
|---|---|
| `provider` | `openai` : tout serveur parlant l'API Chat Completions (Ollama, llama.cpp, vLLM, Mistral, OpenAI…). `claude-cli` : Claude Code avec la connexion qu'il a déjà, comme simple modèle de texte, **sans outils** |
| `model`, `base_url` | le nom envoyé au serveur, et son adresse |
| `api_key_env` | le **nom** de la variable d'environnement qui porte la clé ; la clé ne va jamais dans la config |
| `max_tokens_field` | `max_completion_tokens` pour les serveurs qui l'exigent |
| `price_eur_per_mtok` | `{"input": …, "output": …}`. Sans prix, le coût vaut `null` et une demande avec limite de coût est refusée |

**Agents** : `agents/<nom>.md`. Le champ `role` d'une demande choisit l'agent. L'en-tête donne `model`, `tools` (le
maximum qu'un job peut obtenir), `max_output_tokens` ; le corps donne les instructions.

**Contrats** : `contracts/<nom>.json`, avec `schema` (JSON Schema 2020-12) et `verify`. Un seul vérificateur
existe : `sources_grounded`, qui refuse une source absente du contexte et des réponses d'outils. Il prouve que la
référence existe, pas qu'elle soutient l'affirmation.

**Outils** livrés, en lecture seule : `context_read` (lire un gros élément de contexte par morceaux) et `stats_describe`
(moyenne, écart type, t de Welch).

**Applications clientes** :

```bash
cairn runtime client odyssey --workspace odyssey-demo
```

La commande affiche le jeton une seule fois ; le runtime n'en garde que l'empreinte. Un client ne voit que les jobs de ses
workspaces. Toute modification de la configuration demande un redémarrage.

## API

Toutes les routes `/v1` demandent `Authorization: Bearer <jeton>`.

| Route | Réponse |
|---|---|
| `GET /healthz` | 200, sans jeton |
| `GET /v1/capabilities` | ce qui marche réellement, et les limites |
| `POST /v1/jobs` | 202 `{job_id, request_id, state}` ; 409 même `request_id`, autre contenu ; 422 refus motivé ; 429 file pleine ; 503 |
| `GET /v1/jobs?state=` | les 200 derniers |
| `GET /v1/jobs/{id}` | état, résultat, consommation, erreur |
| `GET /v1/jobs/{id}/events?after=N` | les événements après N : chiffres et étapes, jamais de contenu |
| `POST /v1/jobs/{id}/cancel` | idempotent |

Une demande est décrite par [`examples/odyssey/request.json`](../../examples/odyssey/request.json). Un champ inconnu est refusé.

## À savoir en exploitation

- Un job = un fichier `~/.cairn/runtime/jobs/<id>.jsonl`, lisible par son seul propriétaire. Il contient **tout** ce que
  le client a envoyé et ce que le modèle a répondu. Rien ne le purge encore.
- Un journal illisible empêche le démarrage, avec le nom du fichier : l'ignorer pourrait faire exécuter la même demande
  deux fois.
- Le runtime parle HTTP simple et n'écoute que la machine. Pour l'exposer : un proxy TLS devant, et
  `"behind_tls_proxy": true`.
- La `classification` d'un élément de contexte est conservée, mais rien n'empêche encore d'envoyer un élément
  confidentiel à un modèle distant : c'est au client de ne pas le soumettre.
