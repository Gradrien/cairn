# Plan de migration

L'ordre suit les dépendances techniques. Aucune durée n'est estimée. Chaque étape laisse la suite de tests verte et la TUI
utilisable.

```
 R0 ✅ ──► R1 baseline ──► mémoire, routage (si la mesure les justifie)
  │ └────► R2 API Anthropic native
  ├──────► R6 rétention
  └──────► R3 approbations ──► R4 MCP
                 └───────────► R5 bac à sable ──► outils shell et fichiers
 hébergeur vérifié (disque, réseau) ──► premier job synthétique soumis par la vraie Odyssey ──► (avec R6) données réelles
 S0 CI ──► S1 fiches atomiques ──► S2 extraire les opérations de chantier de la TUI
```

## R0 — Fondation (faite)

Boucle, jobs durables, API, ligne de commande, deux fournisseurs, deux outils, contrat Odyssey.

| Preuve | Où |
|---|---|
| Scénario de référence avec le vrai binaire, tué par `SIGKILL` pendant un appel : l'appel fini n'est pas refait, l'outil n'est pas relancé, la même demande rend le même job | `runtimecmd.TestReferenceScenario` |
| Reprise depuis **chaque** préfixe du journal | `agent.TestResumeFromEveryStep` |
| Un outil d'écriture n'est jamais relancé | `agent.TestWriteToolIsNeverRunTwice` |
| Conformité aux schémas d'Odyssey | `api.TestOdysseyContract` |
| Non-régression | suite existante inchangée |

Dans ces tests, le modèle est un serveur scripté.

**Mesures** (Xeon 2,3 GHz, 4 cœurs, modèle instantané) : environ 1,5 ms par job, tous les `fsync` compris ; environ 26 ms
pour rouvrir 1 000 jobs terminés.

**Avec un vrai modèle** (Qwen2.5-3B quantifié, sur processeur ; runtime tué par `SIGKILL` pendant le premier appel, puis
relancé ; un essai par contrat) :

| Contrat | Résultat |
|---|---|
| `odyssey-recommendation-v1` | reprise correcte, puis **échec** `invalid_output` : trois réponses non conformes sur trois |
| un contrat réduit (résumé, verdict, sources) | reprise correcte, puis succès au premier appel qui a suivi |

Trois leçons :

- La réponse acceptée est **conforme mais fausse** : elle attribue à la variante une valeur de la baseline (0,405) et juge
  l'écart « non significatif » sans l'avoir calculé. Schéma et sources valides ne disent rien de la justesse : d'où R1.
- Le modèle n'a appelé aucun outil, bien qu'on le lui demande. L'aller-retour d'outil n'est donc prouvé qu'avec le
  modèle scripté.
- Pour les petits modèles, il faudra imposer le schéma au décodage (`response_format`), en option par modèle car les
  serveurs divergent. À ajouter dans R1, où l'effet sera mesurable.

`claude-cli` n'a été testé qu'avec un faux exécutable, jamais avec un compte Claude.

## R1 — Baseline

Dix expériences synthétiques (la tâche `g-baseline` d'Odyssey), avec des défauts connus : effet nul, données manquantes,
trop peu de seeds. Un petit client soumet chaque cas plusieurs fois et compte : conformité, conclusion juste, sources,
tokens, durée. À faire avant toute « amélioration » de l'agent, pour pouvoir la juger.

*Finie quand* deux configurations se comparent par une commande.

## R2 — API Anthropic native

SDK Go officiel, blocs de réflexion rejoués à l'identique, donc une place pour la réponse brute du fournisseur dans le
journal. Apporte les outils aux modèles Claude ; `claude-cli` ne les a pas.

## R3 — Approbations

`waiting_approval`, liste des accords en attente, décision idempotente liée à l'appel exact (comme `guard` lie un push à
un commit). Le temps d'attente ne compte pas dans la durée. *Avant tout outil d'écriture.*

## R4 — MCP

Client MCP derrière le registre. Un outil sans déclaration d'effet est traité comme une écriture.

## R5 — Bac à sable

Préalable absolu à un outil shell ou fichier. À ne commencer que si un workflow le demande.

## R6 — Rétention

`DELETE /v1/jobs/{id}` et une durée de conservation. Garder l'empreinte de la demande, sinon supprimer un job permettrait
de le rejouer. *Avant d'y mettre des données personnelles.*

## S0 à S2 — La supervision

- **S0** : une intégration continue qui lance `go vet` et `go test -race`.
- **S1** : `state.Save` par fichier temporaire puis renommage, et détection d'une fiche modifiée entre lecture et
  écriture.
- **S2** : sortir de `tui` les opérations (lancer, relancer, pousser, fermer) vers un paquet sans Bubble Tea, une par une,
  chacune testée avant d'être déplacée. `cairn serve` cesse alors d'être une TUI sans écran.

Ces étapes ne bloquent pas le runtime, et réciproquement.

## Compatibilité

Aucune commande, aucun fichier et aucun raccourci existant ne change. Le runtime n'écrit que dans `~/.cairn/runtime`.
`cairn serve` désignait déjà le moteur des fenêtres natives, d'où `cairn runtime serve`. Une dépendance ajoutée :
`santhosh-tekuri/jsonschema`.

Le journal d'un job n'est relu que par une version qui en connaît tous les événements : revenir à un binaire plus ancien
peut donc empêcher le démarrage, plutôt que mal interpréter un job.
