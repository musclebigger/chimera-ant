// A select's values: "any" for no choice, and each option's ID behind "=",
// so that no ID, whatever string it is, reads as no choice.

/** The value of the option that chooses nothing. */
export const anyValue = "any"

/** The value of the option for id. */
export const asValue = (id: string) => `=${id}`

/** The ID a value chooses, or undefined for none. */
export const fromValue = (value: string): string | undefined => (value === anyValue ? undefined : value.slice(1))
