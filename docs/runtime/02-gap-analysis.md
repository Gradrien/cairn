# Analyse des écarts

Statut : ✅ fait et testé dans cette étape · 🟡 partiel · ⬜ absent, prévu · ⛔ écarté pour l'instant.
Les étapes `R…` et `S…` renvoient au [plan](04-migration.md).

## Matrice

| Capacité | Existant avant | Écart | Modification | Dépend de | Risque | Compatibilité | |
|---|---|---|---|---|---|---|---|
| Boucle d'agent | aucune | totale | `internal/agent` | modèle, outils | boucle sans fin → budgets | ajout | ✅ |
| Cycle de vie des jobs | fiches de chantier | autre notion | `internal/jobs` | — | — | ajout | ✅ |
| Exécution durable, reprise | aucune | totale | un journal par job, relu au démarrage | jobs | effet de bord rejoué → un outil d'écriture n'est jamais relancé | ajout | ✅ |
| Annulation | aucune | totale | contexte Go, état `cancel_requested` | jobs | course avec la fin : documentée | ajout | ✅ |
| Budgets | suivi après coup | pas de limite | réservation avant chaque appel | usage du fournisseur | estimation des tokens (voir D7) | ajout | ✅ |
| Fournisseurs | `claude -p` | un seul, non abstrait | `internal/model` : `openai`, `claude-cli` | — | serveurs « compatibles » inégaux | ajout | 🟡 API Anthropic native : R2 |
| Routage, repli | aucun | — | un agent nomme un alias de modèle | mesures | dégrader sans le voir | — | ⛔ après R1 |
| Coût | dollars, Claude | euros, tout modèle | prix dans la config, sinon `null` | — | prix périmé | `usage` inchangé | ✅ estimé |
| Outils | ceux de l'agent externe | totale | registre, schémas, effets lecture / écriture | — | — | ajout | 🟡 lecture seule |
| MCP | aucun | totale | client MCP derrière le registre | permissions, approbations | serveurs non fiables | — | ⬜ R4 |
| Bac à sable | aucun | totale | exigé avant tout outil shell ou fichier | — | faux sentiment de sécurité | — | ⬜ R5 |
| Permissions | regex sur Bash | autre modèle | agent ∩ demande ∩ registre ; refus par défaut | outils | — | `guard` inchangé | ✅ |
| Approbation humaine | push et PR | dans la boucle | état `waiting_approval` | outils d'écriture | — | — | ⬜ R3 |
| Contexte | prompts à la main | sélection, compression | éléments versionnés, gros éléments lus à la demande | — | — | ajout | 🟡 |
| Mémoire | aucune | totale | — | évaluation | mémoire fausse qui s'installe | — | ⛔ après R1 |
| Évaluation | preuves lues par l'humain | reproductible | contrat JSON Schema + vérificateurs | — | — | ajout | 🟡 baseline : R1 |
| Observabilité | journal texte | traces structurées | événements + journaux JSON | — | contenu privé → exclu des événements | ajout | ✅ |
| Planification | aucune | totale | le client ou `cron` soumet | — | — | — | ⛔ |
| Sessions, agents persistants | sessions de l'agent externe | — | — | un cas réel | — | — | ⛔ |
| API | fichiers + TUI sans écran | totale | HTTP/JSON | jobs | exposition réseau → machine seule | `cairn serve` inchangé | ✅ |
| Moteur de chantiers séparé de la TUI | non | forte | extraction progressive | tests de `mux` | régression | à préserver | ⬜ S2 |

## Le contrat Odyssey

Vérifié par des tests contre les schémas d'Odyssey, copiés sans changement dans `internal/api/testdata/odyssey`.

| Point | Statut |
|---|---|
| `GET /v1/capabilities`, soumission, lecture, annulation, `events?after=` | ✅ |
| 202, 409, 422, 429, 503 ; `Idempotency-Key` = `request_id` | ✅ |
| États, séquence croissante, état terminal stable | ✅ `waiting_approval` n'est jamais émis |
| Refus d'une limite monétaire impossible à tenir | ✅ 422 |
| Usage inconnu = `null` ; coût marqué `estimated` | ✅ |
| Jeton par client, cloisonnement par workspace | ✅ |
| `approvals`, `schedule`, `memory.scoped`, callbacks | non annoncés |

**Adapté.** `role` et `output_contract` sont des énumérations dans le contrat. Pour Cairn, ce sont des noms d'agent et de
contrat fournis en fichiers : aucun mot d'Odyssey n'entre dans le code, et un test le vérifie.

**À corriger côté Odyssey**

1. **`max_tokens: 1000` dans l'exemple est infaisable.** Le schéma de réponse pèse à lui seul 1 118 tokens (tokenizer
   Qwen2.5). Cairn refuse proprement en `budget_tokens_exceeded`. Partir de 40 000 et ajuster sur mesures.
2. **`usage` ne sait pas dire « incomplet ».** Si une panne coupe un appel, ce qu'il a consommé est inconnu et le total
   devient `null`, alors que les autres appels sont connus. Proposition : ajouter `usage.partial` et garder les chiffres.
3. **Le contrat suppose que Cairn est joignable.** Odyssey est hébergée, Cairn écoute la machine locale.
   Tranché : le runtime ira sur le serveur d'Odyssey (D10).
4. **Les énumérations du contrat obligent à le réviser** à chaque nouvel agent. Mieux vaut des noms découverts.
