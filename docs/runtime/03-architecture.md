# Architecture cible

```
  cairn job …     Odyssey     autre application           cairn (TUI)      fenêtres natives
        \            |            /                           |                  |
         ▼           ▼           ▼                            ▼                  ▼
   ┌───────────────────────────────────┐           ┌─────────────────────────────────────┐
   │ api      HTTP/JSON, jetons        │           │ tui + chantier + state + mux + guard│
   │ jobs     cycle de vie, journal    │           │ supervision d'agents externes       │
   │ agent    boucle, budgets, contrôle│           └─────────────────────────────────────┘
   │ model    fournisseurs             │                   inchangée par cette étape
   │ tool     registre, effets         │
   │ schema   JSON Schema              │
   └───────────────────────────────────┘
              même binaire, aucun import de gauche à droite ni de droite à gauche
```

Un **monolithe modulaire**. `TestRuntimeStandsAlone` fait échouer la suite si le runtime importe la TUI, le multiplexeur
ou les chantiers, ou si son code nomme une application.

## Frontières

| Paquet | Fait | Ignore |
|---|---|---|
| `schema` | compiler, valider, forme canonique | tout le reste |
| `model` | traduire une demande vers un fournisseur | budgets, reprises, outils |
| `tool` | décrire et exécuter un outil, dire s'il lit ou écrit | qui l'appelle |
| `agent` | mener **une** tâche jusqu'à une réponse conforme | où son journal est écrit |
| `jobs` | accepter, persister, ordonnancer, reprendre, annuler | HTTP |
| `api` | authentifier, cloisonner, traduire en HTTP | le contenu des contrats |
| `runtimecmd` | configuration, ligne de commande, assemblage | — |

Il n'y a qu'une interface Go, `model.Model`, parce qu'elle a deux implémentations. Les outils sont des valeurs dans une table ;
le stockage est un type concret. Une interface `JobStore` ou `MemoryStore` naîtra avec sa deuxième implémentation.

## Quatre notions à ne pas confondre

| Notion | Ce que c'est | Durée |
|---|---|---|
| **Définition** | un fichier `agents/<nom>.md` : instructions, modèle, outils permis | jusqu'à modification |
| **Session** | une conversation reprise par plusieurs jobs | **n'existe pas** : aucun cas d'usage d'Odyssey ne la demande |
| **Job** | une demande acceptée, avec une *copie* de la définition et du contrat | jusqu'à un état terminal |
| **Tentative** | un passage d'un worker sur un job | jusqu'à la réponse, l'erreur ou la panne |

La copie compte : modifier un fichier d'agent ne change jamais un job en cours, et le journal dit exactement ce qui a tourné.

## Cycle de vie d'un job

```
 queued ──► running ──► succeeded | failed
   │         │   ▲
   │         ▼   │
   │       retrying          (erreur passagère, arrêt propre ou panne)
   ▼
 expired                     (trop vieux pour démarrer)

 queued | running | retrying ──► cancel_requested ──► cancelled | succeeded | failed
```

- Une panne ou une erreur passagère consomme une tentative ; un arrêt propre, non.
- Une annulation peut arriver pendant que la réponse arrive : le job peut alors finir `succeeded`.
- Une réponse non conforme n'est pas une tentative : l'agent reçoit la liste des erreurs, deux fois au plus.

## Cycle de vie de l'agent dans une tentative

1. Relire le journal pour reconstruire la conversation, les budgets et l'étape en cours.
2. Exécuter les appels d'outils encore sans réponse.
3. S'il n'y en a pas et que l'agent a répondu : valider le schéma, puis les vérificateurs. Conforme → fin.
4. Réserver le budget du prochain appel, l'écrire, appeler le modèle, écrire la réponse. Retour en 2.

## Persistance

Un fichier par job, un événement JSON par ligne, `fsync` avant d'agir. **L'état n'est jamais stocké** : il se calcule
en relisant les événements. Il n'y a donc pas deux vérités à réconcilier.

| Arrêt brutal pendant… | Au redémarrage |
|---|---|
| l'écriture d'une ligne | la ligne tronquée, jamais acquittée, est retirée |
| un appel au modèle | l'appel est refait ; le perdu compte dans le budget à sa réservation, et l'usage total devient inconnu |
| un outil de lecture | il est relancé |
| un outil d'écriture | le job échoue en `tool_outcome_unknown` : on ne sait pas s'il a agi |
| après une étape finie | rien n'est refait |

Le runtime ne promet pas « exactement une fois » : c'est impossible face à un service externe. Il promet de ne pas
rejouer un effet dont il ignore l'issue.

## Idempotence

Clé : client + `request_id`. Une empreinte de la demande, indépendante de l'ordre des clés, distingue la répétition
(même job) de la collision (409). L'index se reconstruit depuis les journaux.

## Concurrence

Un processus par dossier (`flock`), un nombre fixe de workers, une file bornée, un verrou pour l'état. L'attente d'une
nouvelle tentative n'occupe pas de worker.

## Budgets

Tokens, coût, durée et appels d'outils valent pour le job entier, toutes tentatives confondues.

- **Appels d'outils, durée** : limites strictes.
- **Tokens** : l'entrée est estimée avant l'appel, recalée sur ce que le fournisseur a compté au précédent, et la sortie
  est plafonnée. Un appel peut dépasser de l'erreur d'estimation ; le job s'arrête alors.
- **Coût** : l'entrée est majorée (un token par octet, plus 2 048 pour ce que le serveur ajoute). La limite tient tant
  que le serveur n'ajoute pas davantage et que le prix configuré est juste.

## Sécurité

- Outils obtenus = registre ∩ définition ∩ demande. Tout le reste est refusé.
- Le contexte est présenté au modèle comme des données. Cela réduit l'injection de prompt, sans l'empêcher ; la vraie
  protection est que l'agent n'a aucun outil d'écriture et ne rend que des *propositions*.
- Les clés restent dans l'environnement ; les événements publics ne portent aucun contenu.

## Ce que je conteste dans la vision

1. **« Dépasser le rôle de harness. »** Il n'y en avait pas. Cairn a deux produits à venir : la supervision d'agents
   externes et le runtime. Les fondre ferait porter à l'un les contraintes de l'autre. Le lien utile, plus tard : que la
   TUI affiche les jobs du runtime, en client.
2. **Huit moteurs.** Context, Memory, Evaluation et Observability comme composants sont prématurés. Le contexte est une
   fonction de la boucle, l'observabilité est le journal, l'évaluation est un client qui soumet des jobs et note les
   réponses.
3. **La mémoire avant la mesure.** Quatre mémoires et leur consolidation, sans baseline, ne pourraient pas être jugées
   utiles ou nuisibles. Et Odyssey possède déjà connaissances et expériences : pour elle, la mémoire est du *contexte
   choisi*.
4. **Le routage de modèles.** Sans mesures par tâche, un routeur est une intuition codée en dur. Un alias par agent
   suffit et se change en une ligne.
5. **La planification dans Cairn.** Odyssey sait quand une veille est due ; elle soumet. Un planificateur ici créerait
   deux sources de vérité.
6. **La communication entre agents.** Aucun des neuf workflows listés ne la demande.
7. **L'amélioration continue et l'acquisition de compétences** sont des programmes de recherche, pas des modules. Leur
   condition d'entrée est une évaluation reproductible.

Le premier risque du projet n'est pas technique : c'est de construire la plateforme avant d'avoir un workflow
utilisé chaque semaine.
