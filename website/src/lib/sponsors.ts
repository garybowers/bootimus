import data from '../../../web/static/sponsors/sponsors.json';

interface SponsorEntry {
  name: string;
  url?: string;
  logo?: string;
  show: string[];
  until?: string;
}

export interface Sponsor {
  name: string;
  url?: string;
  logo?: string;
}

const logos = import.meta.glob<string>('../../../web/static/sponsors/*.{png,webp}', {
  eager: true,
  query: '?url',
  import: 'default',
});

export function getWebsiteSponsors(): Sponsor[] {
  const today = new Date().toISOString().slice(0, 10);
  return (data.sponsors as SponsorEntry[])
    .filter((s) => s.show.includes('website') && (!s.until || s.until >= today))
    .map(({ name, url, logo }) => ({
      name,
      url,
      logo: logo && logos[`../../../web/static/sponsors/${logo}`],
    }));
}
