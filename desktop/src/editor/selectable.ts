// F2.3b (ADR-0040): the editor offers a select field only for a json source, as
// the spec asks. This is presentation, not a graph rule: whether a pointer is
// valid, whether the types pair and what a pointer selects is always the
// engine's answer (can_connect, list_connections, set_edge_select). The renderer
// never parses a pointer.

/** Whether a binding from a source of this declared type offers a select field. */
export const offersSelect = (declaredType: string): boolean => declaredType === 'json'
