# Décisions

Chacune dit ce qui la ferait changer.

**D1 — Ajouter le runtime à côté de la supervision, sans réécrire la TUI.** L'[audit](01-audit.md) ne trouve pas de moteur
agentique à extraire. *À revoir* si la TUI doit piloter des jobs : elle deviendra cliente de l'API.

**D2 — HTTP/JSON sur la machine locale, et rien d'autre.**

| Option | Pour | Contre |
|---|---|---|
| **HTTP/JSON** | tout langage, `curl`, c'est le contrat d'Odyssey | pas de types générés |
| gRPC | types, flux | un outillage de génération pour deux clients ; navigateur mal servi |
| Socket Unix | permissions du système | inutilisable par une application web |
| SDK Go | direct | rend publics des types encore mouvants ; Odyssey n'est pas du code lié à Cairn |
| Fichiers (`native`) | déjà là | perd des requêtes, pas d'erreur en retour |

La CLI passe par la même porte : un seul jeu de règles. *À revoir* pour gRPC si un client a besoin d'un flux à fort débit ;
pour un SDK quand l'API n'aura plus bougé.

**D3 — Un journal JSONL par job, pas de base de données.** Lisible, sans dépendance, écriture mesurée à environ 1,5 ms par
job. *Passer à SQLite* quand il faudra des requêtes entre jobs, plusieurs processus, ou quand la relecture au démarrage
se fera sentir.

**D4 — L'état est calculé, jamais stocké.** Contrepartie : tout nouvel événement doit être compris de `apply`, et un
événement inconnu bloque le démarrage.

**D5 — Un outil d'écriture interrompu n'est jamais relancé.** Le job échoue et un humain tranche. *À assouplir* outil par
outil, pour ceux qui acceptent une clé d'idempotence.

**D6 — Rôles et contrats sont des données.** Un rôle est un fichier d'agent, un contrat un JSON Schema. C'est ce qui
garde Cairn indépendant d'Odyssey.

**D7 — Compter les tokens sans tokenizer.** Chaque fournisseur a le sien. Première version : octets / 3, mesurée fausse
d'un facteur 3 sur des tableaux de nombres (un token par octet). Désormais : un token par chiffre, le reste / 3, recalé
sur le compte réel de l'appel précédent ; et pour l'argent, une majoration. Contrepartie : une limite de coût serrée
refuse des appels qui seraient passés.

**D8 — `claude-cli` est un modèle de texte, sans outils.** Claude Code a sa propre boucle : ses appels d'outils
échapperaient aux permissions, aux budgets et à la reprise de Cairn. Un job qui demande des outils y est refusé.

**D9 — N'annoncer que ce qui marche.** Une capacité absente n'est pas listée, un champ inconnu est refusé, un chiffre
inconnu vaut `null`.

**D10 — Pour Odyssey, le runtime tourne sur le serveur d'Odyssey** (option A, choisie le 29/12/2026). Odyssey est hébergée ; Cairn est sur un portable.

| Option | Pour | Contre |
|---|---|---|
| **A. Runtime sur le serveur d'Odyssey** | simple, toujours là, le contrat tel quel | clés de modèle sur le serveur ; pas de modèle local du portable |
| B. Tunnel vers le portable | modèles locaux | portable éteint = indisponible ; une porte ouverte chez soi |
| C. Cairn va chercher les jobs chez Odyssey | rien d'exposé | nouveau protocole des deux côtés ; Cairn connaîtrait ses clients |

Conséquences : la rétention (R6) passe avant toute donnée réelle, et la configuration est séparée des données pour être
livrée avec l'image. Voir [deploiement.md](deploiement.md). *À revoir* si l'hébergeur n'offre pas de disque persistant, ou
si les données ne doivent jamais quitter le portable (option C).

**D11 — Pas de planificateur, de mémoire, de routeur ni de multi-agent.** Raisons dans
[l'architecture](03-architecture.md#ce-que-je-conteste-dans-la-vision). *À revoir* avec la baseline R1.
