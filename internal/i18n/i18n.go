// Package i18n holds the few strings the panel writes for people outside the
// web interface (alert webhooks), the names of the task kinds (tasks.go,
// shared by the interface, the alerts and the webhook), and the agent's
// messages that carry a key
// (agentrpc.Error.Key, shown translated in a task's error), in the five
// interface languages. The web
// interface has its own catalogue in ui/i18n/locales; terms follow the same
// glossary (ui/i18n/GLOSSARY.md).
package i18n

import (
	"fmt"
	"strings"
)

// Default is the language used when none is chosen or the one asked for is
// not in the catalogue.
const Default = "it"

// catalogue maps a language to its messages. Every language has every key,
// with the same verbs in the same order (TestCatalogueComplete).
var catalogue = map[string]map[string]string{
	"it": {
		"alert.level.error":       "ERRORE",
		"alert.level.warning":     "AVVISO",
		"alert.header":            "CloudGround %s: %s",
		"alert.headerSite":        "CloudGround %s su %s: %s",
		"alert.certRenewal":       "rinnovo del certificato non riuscito: %s",
		"alert.certExpiresOne":    "il certificato scade tra %d giorno",
		"alert.certExpires":       "il certificato scade tra %d giorni",
		"alert.taskFailed":        "operazione non riuscita (%s): %s",
		"alert.serviceFailed":     "%s è in errore: %s",
		"alert.serviceStopped":    "%s è fermo: %s",
		"alert.driftOne":          "%d file gestito è stato modificato fuori dal pannello",
		"alert.drift":             "%d file gestiti sono stati modificati fuori dal pannello",
		"alert.functions_migrate": "alcune funzioni della v0.8 non sono state spostate: %s",
		"alert.rebootMissed":      "il riavvio programmato per %s è saltato: il pannello non era attivo a quell'ora",
		"alert.rebootTask":        "il riavvio programmato per %s è saltato: dopo un'ora era ancora in corso «%s»",
		"alert.rebootHeld":        "il riavvio programmato per %s è saltato dopo un'ora di attesa: %s",
		"alert.rebootFailed":      "il riavvio programmato per %s non è riuscito: %s",
		"alert.rebootNoRestart":   "il riavvio programmato per %s è stato chiesto, ma il server non si è riavviato",
		"alert.deployDrift":       "il sito serve il rilascio %s, non quello che il pannello aveva registrato come attivo (%s)",
		"alert.deployUnverified":  "il rilascio %s è attivo senza la verifica dopo la promozione (è stata annullata)",
		"alert.deployRegressed":   "il rilascio %s è peggiorato dopo la promozione e il rollback automatico non è riuscito",
		"alert.tokenGuessing":     "%s token del connettore non validi dal %s: qualcuno potrebbe tentare di indovinare i token dei siti",
		"alert.siteDown":          "il sito non risponde dal suo indirizzo pubblico: %s",
		"alert.siteCPU":           "il sito ha usato il %s%% della sua CPU per almeno %s minuti",
		"alert.siteMemory":        "il sito ha usato il %s%% del suo limite di memoria per almeno %s minuti",
		"alert.siteDisk":          "il sito occupa %s MB di disco, oltre la soglia di %s MB",
		"alert.vulnsOne":          "%d vulnerabilità nota in WordPress, nei plugin o nei temi: %s",
		"alert.vulns":             "%d vulnerabilità note in WordPress, nei plugin o nei temi: %s",
		"alert.malwareOne":        "%d file con malware noto: %s",
		"alert.malware":           "%d file con malware noto: %s",
		"alert.mailSubject":       "%d avvisi di CloudGround",
		"mail.testSubject":        "CloudGround: messaggio di prova",
		"mail.testBody":           "CloudGround ha inviato questo messaggio tramite il relay di posta di %s. Se lo stai leggendo, l’invio funziona.",
		"migration.tooLargeRatio": "L'archivio si espande oltre %s, %s volte la sua dimensione compressa, il limite. Un amministratore può alzare il limite di espansione nel modulo di migrazione, fino a %s volte.",
		"migration.tooLargeSize":  "L'archivio si espande oltre %s, il massimo che una migrazione può estrarre.",
		"migration.tooLargeDisk":  "L'archivio si espande oltre %s, lo spazio libero su disco a disposizione (%s restano sempre liberi). Libera spazio su disco e riprova.",
		"reboot.packages":         "si stanno installando dei pacchetti",
		"reboot.update":           "si sta aggiornando il pannello",
		"reboot.already":          "il server si sta già riavviando",
		"staging.changed":         "%s è cambiato dopo il confronto: rifai il confronto e scegli di nuovo",
		"staging.mergeGone":       "I file sostituiti da questa unione non sono più conservati, quindi non si può annullare",
		"staging.undoChanged":     "%s è cambiato in produzione dopo l’unione: annullandola perderesti quella modifica",
		"staging.noBaseline":      "Questa copia è stata creata prima della versione 1.2.0: CloudGround non sa che cosa è cambiato. Aggiornala da capo",
		"staging.stopped":         "Fermata prima di toccare la produzione",
		"staging.interrupted":     "Interrotta dai riavvii del pannello prima di finire",
		"staging.unverified":      "Non è stato possibile controllare la produzione dopo l’unione: %s",
		"staging.regressed":       "Dopo l’unione la produzione rispondeva peggio: %s",
		"staging.blockedBroken":   "Unione fermata, la produzione non è cambiata. Nella copia queste pagine danno errore o rispondono in modo diverso: %s",
		"staging.blockedUnsure":   "Unione fermata, la produzione non è cambiata. Il server era troppo occupato per misurare la copia: riprova più tardi",
		"staging.blockedSlower":   "Unione fermata, la produzione non è cambiata. La copia è più lenta: %s. Se in produzione c’è ancora un sito quasi vuoto è normale: scegli «Unisci comunque»",
		"staging.blockedHeavier":  "Unione fermata, la produzione non è cambiata. La copia usa più query o più memoria della produzione",
	},
	"en": {
		"alert.level.error":       "ERROR",
		"alert.level.warning":     "WARNING",
		"alert.header":            "CloudGround %s: %s",
		"alert.headerSite":        "CloudGround %s on %s: %s",
		"alert.certRenewal":       "certificate renewal failed: %s",
		"alert.certExpiresOne":    "certificate expires in %d day",
		"alert.certExpires":       "certificate expires in %d days",
		"alert.taskFailed":        "%s failed: %s",
		"alert.serviceFailed":     "%s has failed: %s",
		"alert.serviceStopped":    "%s is stopped: %s",
		"alert.driftOne":          "%d managed file changed outside the panel",
		"alert.drift":             "%d managed files changed outside the panel",
		"alert.functions_migrate": "some v0.8 functions could not be moved: %s",
		"alert.rebootMissed":      "the reboot planned for %s was skipped: the panel was not running then",
		"alert.rebootTask":        "the reboot planned for %s was skipped: “%s” was still running an hour later",
		"alert.rebootHeld":        "the reboot planned for %s was skipped after waiting an hour: %s",
		"alert.rebootFailed":      "the reboot planned for %s failed: %s",
		"alert.rebootNoRestart":   "the reboot planned for %s was asked for, but the server did not restart",
		"alert.deployDrift":       "the site serves release %s, not the one the panel had recorded as live (%s)",
		"alert.deployUnverified":  "release %s is live without its post-promotion verification (it was canceled)",
		"alert.deployRegressed":   "release %s regressed after its promotion and the automatic rollback failed",
		"alert.tokenGuessing":     "%s invalid connector tokens since %s: something may be guessing the sites' tokens",
		"alert.siteDown":          "the site does not answer from its public address: %s",
		"alert.siteCPU":           "the site has used %s%% of its CPU for at least %s minutes",
		"alert.siteMemory":        "the site has used %s%% of its memory limit for at least %s minutes",
		"alert.siteDisk":          "the site uses %s MB of disk, over its threshold of %s MB",
		"alert.vulnsOne":          "%d known vulnerability in WordPress, its plugins or themes: %s",
		"alert.vulns":             "%d known vulnerabilities in WordPress, its plugins or themes: %s",
		"alert.malwareOne":        "%d file with known malware: %s",
		"alert.malware":           "%d files with known malware: %s",
		"alert.mailSubject":       "%d CloudGround alerts",
		"mail.testSubject":        "CloudGround: test message",
		"mail.testBody":           "CloudGround sent this message through the mail relay of %s. If you are reading it, sending works.",
		"migration.tooLargeRatio": "The archive expands to more than %s, %s times its compressed size, the limit. An administrator can raise the expansion limit in the migration form, up to %s times.",
		"migration.tooLargeSize":  "The archive expands to more than %s, the most a migration may unpack.",
		"migration.tooLargeDisk":  "The archive expands to more than %s, the free disk space for it (%s is kept free). Free some disk space and try again.",
		"reboot.packages":         "packages are being installed",
		"reboot.update":           "the panel is being updated",
		"reboot.already":          "the server is already rebooting",
		"staging.changed":         "%s changed after the comparison: compare again and choose again",
		"staging.mergeGone":       "The files this merge replaced are no longer kept, so it cannot be undone",
		"staging.undoChanged":     "%s changed in production after the merge: undoing it would lose that change",
		"staging.noBaseline":      "This copy was made before version 1.2.0, so CloudGround cannot tell what changed in it. Start it afresh from production",
		"staging.stopped":         "Stopped before production changed",
		"staging.interrupted":     "Interrupted by restarts of the panel before it finished",
		"staging.unverified":      "Production could not be checked after the merge: %s",
		"staging.regressed":       "Production answered worse after the merge: %s",
		"staging.blockedBroken":   "The merge stopped and production has not changed. These pages of the copy fail or answer differently: %s",
		"staging.blockedUnsure":   "The merge stopped and production has not changed. The server was too busy to measure the copy: try again later",
		"staging.blockedSlower":   "The merge stopped and production has not changed. The copy is slower: %s. That is normal when production is still a nearly empty site: choose “Merge anyway”",
		"staging.blockedHeavier":  "The merge stopped and production has not changed. The copy uses more queries or memory than production",
	},
	"fr": {
		"alert.level.error":       "ERREUR",
		"alert.level.warning":     "AVERTISSEMENT",
		"alert.header":            "CloudGround %s\u00a0: %s",
		"alert.headerSite":        "CloudGround %s sur %s\u00a0: %s",
		"alert.certRenewal":       "échec du renouvellement du certificat\u00a0: %s",
		"alert.certExpiresOne":    "le certificat expire dans %d jour",
		"alert.certExpires":       "le certificat expire dans %d jours",
		"alert.taskFailed":        "échec de l’opération (%s)\u00a0: %s",
		"alert.serviceFailed":     "%s est en échec\u00a0: %s",
		"alert.serviceStopped":    "%s est arrêté\u00a0: %s",
		"alert.driftOne":          "%d fichier géré a été modifié en dehors du panneau",
		"alert.drift":             "%d fichiers gérés ont été modifiés en dehors du panneau",
		"alert.functions_migrate": "certaines fonctions de la v0.8 n'ont pas pu être déplacées : %s",
		"alert.rebootMissed":      "le redémarrage prévu pour %s n'a pas eu lieu : le panneau n'était pas actif à ce moment-là",
		"alert.rebootTask":        "le redémarrage prévu pour %s n'a pas eu lieu : « %s » était encore en cours une heure plus tard",
		"alert.rebootHeld":        "le redémarrage prévu pour %s n'a pas eu lieu après une heure d'attente : %s",
		"alert.rebootFailed":      "le redémarrage prévu pour %s a échoué : %s",
		"alert.rebootNoRestart":   "le redémarrage prévu pour %s a été demandé, mais le serveur n'a pas redémarré",
		"alert.deployDrift":       "le site sert la release %s, pas celle que le panneau avait enregistrée comme en ligne (%s)",
		"alert.deployUnverified":  "la release %s est en ligne sans sa vérification après promotion (elle a été annulée)",
		"alert.deployRegressed":   "la release %s a régressé après sa promotion et le rollback automatique a échoué",
		"alert.tokenGuessing":     "%s jetons de connecteur invalides depuis %s\u00a0: quelque chose tente peut-être de deviner les jetons des sites",
		"alert.siteDown":          "le site ne répond pas depuis son adresse publique\u00a0: %s",
		"alert.siteCPU":           "le site a utilisé %s\u00a0%% de son CPU pendant au moins %s minutes",
		"alert.siteMemory":        "le site a utilisé %s\u00a0%% de sa limite de mémoire pendant au moins %s minutes",
		"alert.siteDisk":          "le site occupe %s\u00a0Mo de disque, au-delà de son seuil de %s\u00a0Mo",
		"alert.vulnsOne":          "%d vulnérabilité connue dans WordPress, ses extensions ou ses thèmes\u00a0: %s",
		"alert.vulns":             "%d vulnérabilités connues dans WordPress, ses extensions ou ses thèmes\u00a0: %s",
		"alert.malwareOne":        "%d fichier avec un logiciel malveillant connu\u00a0: %s",
		"alert.malware":           "%d fichiers avec un logiciel malveillant connu\u00a0: %s",
		"alert.mailSubject":       "%d alertes CloudGround",
		"mail.testSubject":        "CloudGround\u00a0: message de test",
		"mail.testBody":           "CloudGround a envoy\u00e9 ce message par le relais de messagerie de %s. Si vous le lisez, l\u2019envoi fonctionne.",
		"migration.tooLargeRatio": "L’archive dépasse %s une fois décompressée, soit %s fois sa taille compressée, la limite. Un administrateur peut relever la limite d’expansion dans le formulaire de migration, jusqu’à %s fois.",
		"migration.tooLargeSize":  "L’archive dépasse %s une fois décompressée, le maximum qu’une migration peut extraire.",
		"migration.tooLargeDisk":  "L’archive dépasse %s une fois décompressée, l’espace disque libre disponible (%s restent toujours libres). Libérez de l’espace disque et réessayez.",
		"reboot.packages":         "des paquets sont en cours d'installation",
		"reboot.update":           "le panneau est en cours de mise à jour",
		"reboot.already":          "le serveur redémarre déjà",
		"staging.changed":         "%s a changé depuis la comparaison : relancez-la et choisissez à nouveau",
		"staging.mergeGone":       "Les fichiers remplacés par cette fusion ne sont plus conservés : impossible de l’annuler",
		"staging.undoChanged":     "%s a changé en production depuis la fusion : l’annuler ferait perdre cette modification",
		"staging.noBaseline":      "Cette copie date d’avant la version 1.2.0 : CloudGround ne peut pas savoir ce qui y a changé. Repartez de la production",
		"staging.stopped":         "Arrêtée avant toute modification de la production",
		"staging.interrupted":     "Interrompue par des redémarrages du panneau avant la fin",
		"staging.unverified":      "La production n’a pas pu être vérifiée après la fusion : %s",
		"staging.regressed":       "Après la fusion, la production répondait moins bien : %s",
		"staging.blockedBroken":   "Fusion arrêtée, la production n’a pas changé. Ces pages de la copie échouent ou répondent autrement : %s",
		"staging.blockedUnsure":   "Fusion arrêtée, la production n’a pas changé. Le serveur était trop occupé pour mesurer la copie : réessayez plus tard",
		"staging.blockedSlower":   "Fusion arrêtée, la production n’a pas changé. La copie est plus lente : %s. C’est normal si la production est encore un site presque vide : choisissez « Fusionner quand même »",
		"staging.blockedHeavier":  "Fusion arrêtée, la production n’a pas changé. La copie utilise plus de requêtes ou de mémoire que la production",
	},
	"es": {
		"alert.level.error":       "ERROR",
		"alert.level.warning":     "AVISO",
		"alert.header":            "CloudGround %s: %s",
		"alert.headerSite":        "CloudGround %s en %s: %s",
		"alert.certRenewal":       "no se pudo renovar el certificado: %s",
		"alert.certExpiresOne":    "el certificado caduca en %d día",
		"alert.certExpires":       "el certificado caduca en %d días",
		"alert.taskFailed":        "la operación ha fallado (%s): %s",
		"alert.serviceFailed":     "%s ha fallado: %s",
		"alert.serviceStopped":    "%s está detenido: %s",
		"alert.driftOne":          "%d archivo gestionado se ha modificado fuera del panel",
		"alert.drift":             "%d archivos gestionados se han modificado fuera del panel",
		"alert.functions_migrate": "algunas funciones de la v0.8 no se han podido trasladar: %s",
		"alert.rebootMissed":      "el reinicio programado para %s se ha omitido: el panel no estaba activo a esa hora",
		"alert.rebootTask":        "el reinicio programado para %s se ha omitido: «%s» seguía en curso una hora después",
		"alert.rebootHeld":        "el reinicio programado para %s se ha omitido tras una hora de espera: %s",
		"alert.rebootFailed":      "el reinicio programado para %s ha fallado: %s",
		"alert.rebootNoRestart":   "el reinicio programado para %s se pidió, pero el servidor no se ha reiniciado",
		"alert.deployDrift":       "el sitio sirve la release %s, no la que el panel había registrado como en producción (%s)",
		"alert.deployUnverified":  "la release %s está en producción sin su verificación tras la promoción (se canceló)",
		"alert.deployRegressed":   "la release %s empeoró tras su promoción y el rollback automático falló",
		"alert.tokenGuessing":     "%s tokens de conector no válidos desde %s: puede que alguien intente adivinar los tokens de los sitios",
		"alert.siteDown":          "el sitio no responde desde su dirección pública: %s",
		"alert.siteCPU":           "el sitio ha usado el %s%% de su CPU durante al menos %s minutos",
		"alert.siteMemory":        "el sitio ha usado el %s%% de su límite de memoria durante al menos %s minutos",
		"alert.siteDisk":          "el sitio ocupa %s MB de disco, por encima de su umbral de %s MB",
		"alert.vulnsOne":          "%d vulnerabilidad conocida en WordPress, sus plugins o temas: %s",
		"alert.vulns":             "%d vulnerabilidades conocidas en WordPress, sus plugins o temas: %s",
		"alert.malwareOne":        "%d archivo con malware conocido: %s",
		"alert.malware":           "%d archivos con malware conocido: %s",
		"alert.mailSubject":       "%d alertas de CloudGround",
		"mail.testSubject":        "CloudGround: mensaje de prueba",
		"mail.testBody":           "CloudGround ha enviado este mensaje a través del relay de correo de %s. Si lo lees, el envío funciona.",
		"migration.tooLargeRatio": "El archivo se expande a más de %s, %s veces su tamaño comprimido, el límite. Un administrador puede aumentar el límite de expansión en el formulario de migración, hasta %s veces.",
		"migration.tooLargeSize":  "El archivo se expande a más de %s, el máximo que una migración puede extraer.",
		"migration.tooLargeDisk":  "El archivo se expande a más de %s, el espacio libre en disco disponible (%s se mantienen libres). Libera espacio en disco y vuelve a intentarlo.",
		"reboot.packages":         "se están instalando paquetes",
		"reboot.update":           "el panel se está actualizando",
		"reboot.already":          "el servidor ya se está reiniciando",
		"staging.changed":         "%s ha cambiado después de la comparación: repítela y vuelve a elegir",
		"staging.mergeGone":       "Los archivos que sustituyó esta fusión ya no se conservan, así que no se puede deshacer",
		"staging.undoChanged":     "%s ha cambiado en producción después de la fusión: deshacerla perdería ese cambio",
		"staging.noBaseline":      "Esta copia es anterior a la versión 1.2.0, así que CloudGround no sabe qué ha cambiado en ella. Vuelve a partir de producción",
		"staging.stopped":         "Detenida antes de tocar producción",
		"staging.interrupted":     "Interrumpida por reinicios del panel antes de terminar",
		"staging.unverified":      "No se ha podido comprobar producción después de la fusión: %s",
		"staging.regressed":       "Después de la fusión, producción respondía peor: %s",
		"staging.blockedBroken":   "Fusión detenida, producción no ha cambiado. Estas páginas de la copia fallan o responden de otra manera: %s",
		"staging.blockedUnsure":   "Fusión detenida, producción no ha cambiado. El servidor estaba demasiado ocupado para medir la copia: vuelve a intentarlo más tarde",
		"staging.blockedSlower":   "Fusión detenida, producción no ha cambiado. La copia es más lenta: %s. Es normal si en producción todavía hay un sitio casi vacío: elige «Fusionar de todos modos»",
		"staging.blockedHeavier":  "Fusión detenida, producción no ha cambiado. La copia usa más consultas o más memoria que producción",
	},
	"de": {
		"alert.level.error":       "FEHLER",
		"alert.level.warning":     "WARNUNG",
		"alert.header":            "CloudGround %s: %s",
		"alert.headerSite":        "CloudGround %s bei %s: %s",
		"alert.certRenewal":       "Zertifikatserneuerung fehlgeschlagen: %s",
		"alert.certExpiresOne":    "Zertifikat läuft in %d Tag ab",
		"alert.certExpires":       "Zertifikat läuft in %d Tagen ab",
		"alert.taskFailed":        "Vorgang fehlgeschlagen (%s): %s",
		"alert.serviceFailed":     "%s ist fehlgeschlagen: %s",
		"alert.serviceStopped":    "%s ist gestoppt: %s",
		"alert.driftOne":          "%d verwaltete Datei wurde außerhalb des Panels geändert",
		"alert.drift":             "%d verwaltete Dateien wurden außerhalb des Panels geändert",
		"alert.functions_migrate": "einige Funktionen aus v0.8 konnten nicht verschoben werden: %s",
		"alert.rebootMissed":      "der für %s geplante Neustart ist ausgefallen: das Panel lief zu dieser Zeit nicht",
		"alert.rebootTask":        "der für %s geplante Neustart ist ausgefallen: „%s“ lief eine Stunde später noch",
		"alert.rebootHeld":        "der für %s geplante Neustart ist nach einer Stunde Wartezeit ausgefallen: %s",
		"alert.rebootFailed":      "der für %s geplante Neustart ist fehlgeschlagen: %s",
		"alert.rebootNoRestart":   "der für %s geplante Neustart wurde angefordert, aber der Server hat nicht neu gestartet",
		"alert.deployDrift":       "die Website liefert Release %s aus, nicht das, das das Panel als live erfasst hatte (%s)",
		"alert.deployUnverified":  "Release %s ist live ohne die Prüfung nach der Freigabe (sie wurde abgebrochen)",
		"alert.deployRegressed":   "Release %s hat sich nach der Freigabe verschlechtert und der automatische Rollback ist fehlgeschlagen",
		"alert.tokenGuessing":     "%s ungültige Connector-Tokens seit %s: möglicherweise versucht jemand, die Tokens der Websites zu erraten",
		"alert.siteDown":          "die Website antwortet nicht über ihre öffentliche Adresse: %s",
		"alert.siteCPU":           "die Website hat %s %% ihrer CPU mindestens %s Minuten lang genutzt",
		"alert.siteMemory":        "die Website hat %s %% ihres Speicherlimits mindestens %s Minuten lang genutzt",
		"alert.siteDisk":          "die Website belegt %s MB Speicherplatz, mehr als ihr Schwellenwert von %s MB",
		"alert.vulnsOne":          "%d bekannte Sicherheitslücke in WordPress, seinen Plugins oder Themes: %s",
		"alert.vulns":             "%d bekannte Sicherheitslücken in WordPress, seinen Plugins oder Themes: %s",
		"alert.malwareOne":        "%d Datei mit bekannter Schadsoftware: %s",
		"alert.malware":           "%d Dateien mit bekannter Schadsoftware: %s",
		"alert.mailSubject":       "%d CloudGround-Warnungen",
		"mail.testSubject":        "CloudGround: Testnachricht",
		"mail.testBody":           "Diese Nachricht hat CloudGround über das Mail-Relay von %s gesendet. Wenn du sie liest, funktioniert der Versand.",
		"migration.tooLargeRatio": "Das Archiv entpackt sich auf mehr als %s, das %s-Fache seiner komprimierten Größe und damit das Limit. Ein Administrator kann das Expansionslimit im Migrationsformular erhöhen, bis zum %s-Fachen.",
		"migration.tooLargeSize":  "Das Archiv entpackt sich auf mehr als %s, das Maximum, das eine Migration entpacken darf.",
		"migration.tooLargeDisk":  "Das Archiv entpackt sich auf mehr als %s, den freien Speicherplatz dafür (%s bleiben immer frei). Gib Speicherplatz frei und versuche es erneut.",
		"reboot.packages":         "es werden gerade Pakete installiert",
		"reboot.update":           "das Panel wird gerade aktualisiert",
		"reboot.already":          "der Server startet bereits neu",
		"staging.changed":         "%s hat sich seit dem Vergleich geändert: Vergleiche erneut und wähle neu",
		"staging.mergeGone":       "Die ersetzten Dateien werden nicht mehr aufbewahrt, daher lässt sich diese Übernahme nicht zurücknehmen",
		"staging.undoChanged":     "%s hat sich nach der Übernahme in der Produktion geändert: Beim Zurücknehmen ginge diese Änderung verloren",
		"staging.noBaseline":      "Diese Kopie stammt aus der Zeit vor Version 1.2.0, CloudGround weiß daher nicht, was darin geändert wurde. Beginne neu mit dem Stand der Produktion",
		"staging.stopped":         "Angehalten, bevor sich die Produktion geändert hat",
		"staging.interrupted":     "Durch Neustarts des Panels vor dem Ende unterbrochen",
		"staging.unverified":      "Die Produktion konnte nach der Übernahme nicht geprüft werden: %s",
		"staging.regressed":       "Nach der Übernahme antwortete die Produktion schlechter: %s",
		"staging.blockedBroken":   "Übernahme angehalten, die Produktion ist unverändert. Diese Seiten der Kopie schlagen fehl oder antworten anders: %s",
		"staging.blockedUnsure":   "Übernahme angehalten, die Produktion ist unverändert. Der Server war zu ausgelastet, um die Kopie zu messen: Versuche es später erneut",
		"staging.blockedSlower":   "Übernahme angehalten, die Produktion ist unverändert. Die Kopie ist langsamer: %s. Das ist normal, wenn in der Produktion noch eine fast leere Website liegt: Wähle „Trotzdem übernehmen“",
		"staging.blockedHeavier":  "Übernahme angehalten, die Produktion ist unverändert. Die Kopie braucht mehr Abfragen oder mehr Speicher als die Produktion",
	},
}

// Supported reports whether lang has a catalogue.
func Supported(lang string) bool {
	_, ok := catalogue[lang]
	return ok
}

// T formats the message key in lang, falling back to Default for an unknown
// language and to English for a key missing in lang. An unknown key is
// returned as it is.
func T(lang, key string, args ...any) string {
	msgs, ok := catalogue[lang]
	if !ok {
		msgs = catalogue[Default]
	}
	f, ok := msgs[key]
	if !ok {
		if f, ok = catalogue["en"][key]; !ok {
			return key
		}
	}
	return fmt.Sprintf(f, args...)
}

// N is T for a message with a count: key+"One" when n is 1, key otherwise
// (all five languages have one singular and one plural form). n is passed
// as the first argument.
func N(lang, key string, n int, args ...any) string {
	if n == 1 {
		key += "One"
	}
	return T(lang, key, append([]any{n}, args...)...)
}

// FromAcceptLanguage is the first language of an Accept-Language header
// that has a catalogue ("de-DE,de;q=0.9" gives "de"), or "" if none has.
// Quality values are not weighed: browsers and the panel's interface list
// languages in order of preference.
func FromAcceptLanguage(header string) string {
	for _, part := range strings.Split(header, ",") {
		tag, _, _ := strings.Cut(strings.TrimSpace(part), ";")
		primary, _, _ := strings.Cut(tag, "-")
		if l := strings.ToLower(primary); Supported(l) {
			return l
		}
	}
	return ""
}
