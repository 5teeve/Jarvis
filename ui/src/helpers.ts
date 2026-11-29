/** Petites fonctions partagées par les écrans, sans dépendance UI. */
export function errorMessage(error: unknown): string {
  return error instanceof Error && error.message
    ? error.message
    : 'Une erreur inattendue est survenue.';
}

const accents: Record<string, string> = {
  à: 'a',
  á: 'a',
  â: 'a',
  ä: 'a',
  ã: 'a',
  å: 'a',
  ç: 'c',
  è: 'e',
  é: 'e',
  ê: 'e',
  ë: 'e',
  ì: 'i',
  í: 'i',
  î: 'i',
  ï: 'i',
  ñ: 'n',
  ò: 'o',
  ó: 'o',
  ô: 'o',
  ö: 'o',
  õ: 'o',
  ù: 'u',
  ú: 'u',
  û: 'u',
  ü: 'u',
  ý: 'y',
  ÿ: 'y',
  œ: 'oe',
  æ: 'ae',
};

/** Reproduit la suggestion de domaine du cœur pour un nom et un suffixe donnés. */
export function suggestDomain(name: string, suffix: string): string {
  const normalized = name
    .trim()
    .toLowerCase()
    .replace(/[àáâäãåçèéêëìíîïñòóôöõùúûüýÿœæ]/g, (letter) => accents[letter] ?? letter);
  let label = '';
  for (const character of normalized) {
    if ((character >= 'a' && character <= 'z') || (character >= '0' && character <= '9')) {
      label += character;
    } else if (label.length > 0 && !label.endsWith('-')) {
      label += '-';
    }
  }
  label = label.replace(/-+$/, '').slice(0, 40).replace(/-+$/, '') || 'projet';
  const cleanSuffix = suffix.trim().replace(/^\./, '');
  return cleanSuffix ? `${label}.${cleanSuffix}` : label;
}

const timeFormatter = new Intl.DateTimeFormat('fr-FR', {
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
});

export function formatTime(value: string): string {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? value : timeFormatter.format(date);
}
