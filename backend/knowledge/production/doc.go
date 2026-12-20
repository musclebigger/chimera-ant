// Package production is the knowledge production layer (blueprint objects 45,
// 29 and 28): each Worker group's own place for its output, Work 1 to Work n.
// A Worker group writes its work there itself, once Task Agents accepted it,
// each as soon as it is accepted, without waiting for the others; it is never
// changed afterwards. Its candidates are facts of production, not nodes of
// the semantic layer; their fields are what the semantic layer cites as
// evidence.
package production
