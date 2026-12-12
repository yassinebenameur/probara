import './home.css';
import { SiteHeader } from '@/components/SiteHeader';
import { SiteFooter } from '@/components/SiteFooter';
import HomeSections from '@/components/HomeSections';
import IncidentDemo from '@/components/IncidentDemo';

export default function HomePage() {
  return (
    <div className="home">
      <SiteHeader />
      <main>
        <IncidentDemo />
        <HomeSections />
      </main>
      <SiteFooter />
    </div>
  );
}
