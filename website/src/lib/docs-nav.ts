export interface DocLink {
  slug: string;
  title: string;
  description?: string;
}

export interface DocSection {
  title: string;
  items: DocLink[];
}

export const docsNav: DocSection[] = [
  {
    title: 'Getting started',
    items: [
      { slug: 'deployment', title: 'Deployment', description: 'Docker, binary, networking, and storage.' },
      { slug: 'appliance',  title: 'USB Appliance', description: 'Flashable Alpine + bootimus image for portable PXE servers.' },
      { slug: 'multi-site', title: 'Multi-Site',    description: 'Read-only branch replicas that mirror a primary.' },
    ],
  },
  {
    title: 'Configuration',
    items: [
      { slug: 'dhcp',           title: 'DHCP',           description: 'proxyDHCP and external DHCP server config (ISC, Dnsmasq, MikroTik, etc.).' },
      { slug: 'secure-boot',    title: 'Secure Boot',    description: 'Netboot UEFI Secure Boot machines with the built-in signed bootloader chain.' },
      { slug: 'raspberry-pi',   title: 'Raspberry Pi',   description: 'SD-card-free netboot for Pi 3 and Pi 4 boards via the embedded UEFI firmware.' },
      { slug: 'authentication', title: 'Authentication', description: 'JWT, LDAP/Active Directory, OIDC, two-factor, API tokens.' },
    ],
  },
  {
    title: 'Operations',
    items: [
      { slug: 'admin',           title: 'Admin Console',   description: 'Web UI tour and REST API reference.' },
      { slug: 'images',          title: 'Image Management', description: 'Upload ISOs, extract kernels, netboot support.' },
      { slug: 'clients',         title: 'Client Management', description: 'MAC ACLs, auto-discovery, next boot, WoL, SAN boot, remote console.' },
      { slug: 'disk-imaging',    title: 'Disk Imaging',      description: 'Capture a client disk with Clonezilla and deploy it to one client or a group.' },
      { slug: 'kubernetes',      title: 'Kubernetes',        description: 'Boot machines into Sidero Omni from a PXE link, or into your own Talos and Flatcar clusters.' },
      { slug: 'package-mirrors', title: 'Package Mirrors',   description: 'Local pacman, apt and rpm repositories with snapshots, held-back updates and rollback.' },
      { slug: 'deployment-profiles', title: 'Deployment Profiles', description: 'Profiles that bundle image, auto-install, SAN and bootloader settings, and rules that enrol new machines into them.' },
      { slug: 'auto-install',    title: 'Auto-Install',     description: 'Unattended Windows / Ubuntu / Debian / kickstart installs.' },
      { slug: 'distro-profiles', title: 'Distro Profiles',  description: 'Data-driven distro detection and boot params.' },
    ],
  },
];

export function flatNav(): DocLink[] {
  return docsNav.flatMap((s) => s.items);
}

export function findNeighbours(slug: string): { prev?: DocLink; next?: DocLink } {
  const flat = flatNav();
  const i = flat.findIndex((l) => l.slug === slug);
  if (i < 0) return {};
  return {
    prev: i > 0 ? flat[i - 1] : undefined,
    next: i < flat.length - 1 ? flat[i + 1] : undefined,
  };
}
