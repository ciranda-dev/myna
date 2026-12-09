export type Plural = { one: string; other: string; many?: string };
export type Message = string | Plural;
export type Messages = Record<string, Message>;
export type Translation<T> = { [K in keyof T]: T[K] extends string ? string : Plural };
