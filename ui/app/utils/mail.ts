/** The security a mail port speaks, for the ports that have one. */
const PORT_SECURITY: Record<string, 'starttls' | 'tls'> = { 465: 'tls', 587: 'starttls' }

/** The security to suggest when the one chosen is not the port's; '' when they agree. */
export function mailSecurityFor(port: string, security: string): '' | 'starttls' | 'tls' {
  const want = PORT_SECURITY[port.trim()]
  return want && want !== (security || 'starttls') ? want : ''
}
