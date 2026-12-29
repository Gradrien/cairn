# Audit — Cairn au commit `7971d15`

Méthode : lecture du code, exécution des tests avec `-race -cover`, comptages. Les chiffres viennent de ces mesures.

## Le constat principal

**Cairn n'est pas aujourd'hui un harness d'agents.** Il n'a ni boucle d'agent, ni client de modèle, ni moteur d'outils. C'est
un **poste de supervision** : il montre l'état de tickets (« chantiers ») et pilote des agents *externes* (Claude Code, Codex)
qui tournent dans les panneaux d'un multiplexeur (herdr, app Herdr, Rex).

Il n'y a donc pas de moteur agentique à extraire de la TUI. Le runtime est à **ajouter à côté**. C'est une bonne
nouvelle pour le risque (la TUI n'a pas à bouger), mais cela infirme l'hypothèse « le moteur existe, il faut le découpler ».

## Carte

19 718 lignes de Go hors tests, 4 480 de tests, un seul binaire.

| Paquet | Lignes | Responsabilité | Dépend de |
|---|---:|---|---|
| `tui` | 11 773 | écran, **et** toute l'orchestration des chantiers | presque tout |
| `mux` | 1 970 | piloter le multiplexeur, trois implémentations | config, prompted |
| `state` | 1 145 | lire et écrire les fiches Markdown | — |
| `tracker` | 845 | Linear, tracker maison, ou aucun | config, state |
| `chantier` | 597 | rapprocher ticket, fiche, worktree, agents ; prompts | mux, state, tracker |
| `usage` | 478 | tokens et coût, lus dans les transcripts Claude Code | — |
| `config` | 427 | `~/.cairn/config.json` | usage |
| `guard` | 266 | hooks Claude Code : bloquer push et PR sans accord | chantier, state, journal, prompted |
| `native` | 189 | échange par fichiers avec les fenêtres natives | config |
| autres | ~1 800 | `prthread`, `localtest`, `update`, `images`, `home`, `progress`, `journal`, `prompted`, `ci`, `i18n` | — |

Il n'y a pas de cycle entre paquets. Le problème n'est pas l'enchevêtrement, c'est la concentration dans `tui`.

## Une exécution existante, suivie de bout en bout

`Planifier` : `tui/launch.go` crée le worktree (`mux.CreateWorktree`), démarre l'agent dans un panneau (`mux.StartAgent`),
puis y *tape* le prompt (`mux.Prompt`). Dès lors, Cairn ne contrôle plus rien : l'agent met à jour
`~/.cairn/chantiers/<TICKET>.md`, et Cairn relit ce fichier périodiquement. L'état dépend donc de la discipline de
l'agent, pas d'un protocole.

Seule exécution sans écran : la question posée à côté (`tui/howto.go:436`, réutilisée par la relecture de PR). Elle lance
`claude -p` avec des outils de lecture, cinq minutes maximum, le prompt en argument de commande (visible dans `ps`), sans
persistance ni reprise.

## Par thème

**Fournisseurs.** Aucun appel de modèle. Le type d'agent est configurable, mais les modèles, l'usage et les hooks ne
connaissent que Claude Code. Les prix sont une table en dollars dans le code.

**Outils et permissions.** `guard` filtre des commandes Bash par expressions régulières (`git push`, `gh pr …`) et laisse
passer en cas de doute, par choix. C'est un bon garde-fou contre l'étourderie, pas une frontière de sécurité. Le meilleur
mécanisme est ailleurs : une autorisation de push est liée à **un commit précis**.

**Persistance.** Des fiches Markdown et un journal texte. `state.Save` réécrit le fichier entier (`os.WriteFile`), sans
fichier temporaire ni verrou, alors que l'agent, Cairn et `guard` écrivent les mêmes fiches : une mise à jour
peut être perdue, et un arrêt au mauvais moment peut tronquer la fiche.

**Couplage TUI / moteur.** `tui.Model` compte environ 84 champs et mêle présentation, données et opérations. Huit fichiers
de `tui` appellent directement `mux` pour créer, démarrer, arrêter ou écrire à un agent. Preuve la plus nette :
`cairn serve`, le « moteur » des fenêtres natives, **est** la TUI entière lancée sans affichage (`main.go`, `Headless()`).

**Concurrence.** Des commandes Bubble Tea et des minuteries. Pas de limite au parallélisme, presque pas d'annulation
(`context` n'apparaît que dans la question à côté et la mise à jour). Les requêtes des fenêtres natives sont supprimées
*avant* d'être exécutées (`native.Take`) : au plus une fois, et une panne les perd.

## Solide, limitant

| À garder tel quel | Pourquoi |
|---|---|
| `tracker.Tracker` | petite interface, trois usages réels |
| `mux.Backend` | trois implémentations la justifient |
| `state` (lecture) | tolérant, bien testé |
| `guard` | accord lié à un commit |
| `usage` | lecture incrémentale correcte |

| Limitant | Conséquence |
|---|---|
| `tui.Model` comme moteur | impossible d'offrir la supervision à un autre client sans Bubble Tea |
| fiche Markdown comme base d'état | pas de transaction, pas d'historique, plusieurs écrivains |
| `mux` choisi globalement | un seul multiplexeur par processus |
| vérification du multiplexeur au démarrage (`main.go`) | rien ne pouvait tourner sans écran |

## Tests

Tous passent, `-race` compris. Couverture : `prompted` 96 %, `state` 90, `usage` 86, `chantier` 83, `localtest` 80, `guard`
79, `native` 73, `journal` 70, `config` 60, `tui` 59, `update` 48, `tracker` 43, `prthread` 35, **`mux` 11**. Rien pour
`ci`, `home`, `i18n`, `images`, `progress`. Aucune intégration continue : les tests ne tournent qu'à l'installation.

## Dette et risques de migration

| Risque | Gravité | Réponse |
|---|---|---|
| Réécrire la TUI pour « extraire un moteur » qui n'existe pas | haute | ne pas le faire ; ajouter le runtime à côté |
| `state.Save` non atomique, plusieurs écrivains | moyenne | étape S1 du [plan](04-migration.md) |
| `mux` presque sans tests | moyenne | le tester avant tout déplacement de code |
| `native.Take` perd une requête sur panne | faible | accepté : l'humain voit que rien ne s'est passé |
| Pas d'intégration continue | moyenne | étape S0 |
