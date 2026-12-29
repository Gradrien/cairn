# Installer le runtime sur le serveur d'Odyssey

Décision [D10](decisions.md). Le `Dockerfile` à la racine construit une image du runtime seul : binaire statique, utilisateur
sans privilèges, environ 34 Mo, compatible avec un système de fichiers en lecture seule hors de `/data`.

## À vérifier d'abord chez l'hébergeur

| Il faut | Sinon |
|---|---|
| un second conteneur à côté d'Odyssey, ou un service séparé | lancer le binaire dans une VM ; le runtime ne se loge pas dans une fonction sans serveur |
| **un disque persistant** monté sur `/data` | les jobs et l'idempotence sont perdus à chaque déploiement : ne pas installer |
| **une seule instance** | la seconde refuse de démarrer (verrou sur le dossier) |
| un réseau privé entre les deux, ou TLS devant le runtime | le jeton passerait en clair |
| des variables secrètes | — |
| sortie réseau vers le modèle | — |

D'après les specs, Odyssey est hébergée sur Spinup, chez Yalink. Ces specs d'Odyssey demandent de vérifier que l'hébergement d'un projet
personnel y est autorisé, et de ne pas y utiliser les clés de l'entreprise.

## Configuration

Elle vit dans un dossier à part (`CAIRN_RUNTIME_CONFIG`, `/etc/cairn` dans l'image) et ne contient aucun secret : elle peut
être versionnée avec Odyssey. Sur votre poste, depuis le dépôt d'Odyssey :

```bash
export CAIRN_RUNTIME_CONFIG="$PWD/cairn"
```

```bash
cairn runtime init
```

```bash
cairn runtime client odyssey --workspace odyssey-demo
```

La dernière commande affiche le jeton à mettre dans les secrets **d'Odyssey** ; le fichier n'en garde que l'empreinte.
Copier ensuite `agents/` et `contracts/` depuis `examples/odyssey`, puis régler dans `cairn/config.json` :

```json
"addr": "0.0.0.0:7717",
"behind_tls_proxy": true,
"models": {
  "default": { "provider": "openai", "model": "…", "base_url": "https://…/v1", "api_key_env": "MODEL_API_KEY" }
}
```

`behind_tls_proxy` est votre engagement : le runtime n'est joignable que par un proxy TLS ou un réseau privé. Il ne peut
pas le vérifier. `claude-cli` n'est pas utilisable dans cette image.

## Image

```bash
docker build --build-arg REV=$(git rev-parse HEAD) -t cairn-runtime .
```

Puis, côté Odyssey, une image qui ajoute la configuration :

```dockerfile
FROM cairn-runtime
COPY --chown=nonroot:nonroot cairn/ /etc/cairn/
```

`--chown` est nécessaire : `config.json` n'est lisible que par son propriétaire.

```bash
docker run -d --name cairn --read-only --network odyssey -e MODEL_API_KEY -v cairn-data:/data cairn-odyssey
```

Ne pas publier le port. Odyssey appelle `http://cairn:7717` avec son jeton. Un volume monté depuis l'hôte doit appartenir à
l'utilisateur 65532.

## Exploitation

- **Mise à jour** : arrêter l'ancien conteneur avant de lancer le nouveau. Les jobs en cours reprennent.
- **Santé** : `GET /healthz` pour la plateforme ; l'image a aussi son `HEALTHCHECK`.
- **Sauvegarde** : `/data/runtime/jobs`. Ces fichiers contiennent tout ce qu'Odyssey a envoyé.
- **Avant des données réelles** : la suppression et la rétention (R6) n'existent pas encore. Jusque-là, uniquement des
  expériences synthétiques.

## Ce qui a été essayé

Avec Docker, un faux modèle et un système de fichiers en lecture seule : démarrage, jeton, soumission, conteneur tué en
plein appel puis remplacé (le job reprend et réussit), arrêt propre, seconde instance refusée. Le réseau était celui de
l'hôte : le réseau privé nommé, le serveur d'Odyssey et un modèle distant n'ont **pas** été essayés.
