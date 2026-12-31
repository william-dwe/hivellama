// Inline, so that the page loads nothing from elsewhere.
const PATHS = {
  bee: 'M12 9c-2.5 0-4 2.3-4 5.6S9.6 21.5 12 21.5s4-3.6 4-6.9S14.5 9 12 9zM8.2 13.2h7.6M8.4 17.2h7.2M8.6 11.4C5.4 11.6 2.6 10 2.8 8s3.8-2.2 7.4 1.6M15.4 11.4c3.2.2 6-1.4 5.8-3.4s-3.800-2.200-7.400 1.600M10.500 9.200 9 4.500M13.500 9.200 15 4.500',
  gear: 'M4 6h9M17 6h3M15 4v4M4 12h3M11 12h9M9 10v4M4 18h11M19 18h1M17 16v4',
  chat: 'M4 5h16v11H9l-5 4z',
  vector: 'M6 4a2 2 0 1 0 0 4 2 2 0 0 0 0-4zM18 9a2 2 0 1 0 0 4 2 2 0 0 0 0-4zM8 16a2 2 0 1 0 0 4 2 2 0 0 0 0-4zM8 6.500 16 10.500M16.500 12.500l-7 4.500M6.500 8l1 8',
  bolt: 'M13 3 5 14h6l-1 7 8-11h-6z',
  chevron: 'M9 6l6 6-6 6',
  link: 'M10 14a4 4 0 0 0 5.700 0l3-3a4 4 0 0 0-5.700-5.700l-1 1M14 10a4 4 0 0 0-5.700 0l-3 3a4 4 0 0 0 5.700 5.700l1-1',
  adapters: 'M4 6h6l8 12h2M4 18h6l2-3M15 9l3-3h2M18 3l3 3-3 3M18 15l3 3-3 3',
  usage: 'M4 20V10M10 20V4M16 20v-7M22 20H2',
  copy: 'M9 9h11v11H9zM5 15H4V4h11v1',
  eye: 'M2 12s4-7 10-7 10 7 10 7-4 7-10 7S2 12 2 12zM12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6z',
  up: 'M6 15l6-6 6 6',
  down: 'M6 9l6 6 6-6',
  models: 'M12 3 3 8l9 5 9-5-9-5zM3 13l9 5 9-5',
  sun: 'M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8zM12 2v2M12 20v2M2 12h2M20 12h2M5 5l1.500 1.500M17.500 17.500 19 19M19 5l-1.500 1.500M6.500 17.500 5 19',
  moon: 'M20 14.500A8 8 0 0 1 9.500 4a8 8 0 1 0 10.500 10.500z',
  out: 'M9 4H5v16h4M16 8l4 4-4 4M20 12H9',
  device: 'M4 5h16v11H4zM2 20h20',
  minus: 'M5 12h14',
  fit: 'M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5',
  plus: 'M12 5v14M5 12h14',
  key: 'M8 11a4 4 0 1 0 0 8 4 4 0 0 0 0-8zM11 12l8-8M16 7l3 3M14 9l2 2',
  ban: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM5.7 5.7l12.6 12.6',
  edit: 'M4 20h4L19 9l-4-4L4 16v4zM13.5 6.5l4 4',
  trash: 'M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13M10 11v5M14 11v5',
}

export type IconName = keyof typeof PATHS

export function Icon({ name }: { name: IconName }) {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round"
      strokeLinejoin="round" aria-hidden="true">
      <path d={PATHS[name]} />
    </svg>
  )
}
