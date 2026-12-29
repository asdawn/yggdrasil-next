package dataspec

// BookTemplate deliberately ignores item numbering: the archer and mage
// template families are in a different order from their protocol jobs.
func (p *NextPack) BookTemplate(job, no int) (int, bool) {
	if p == nil || no < 2 || no > 4 || job < 1 || job > 5 {
		return 0, false
	}
	id := 0
	for _, it := range p.Items {
		// Retired books still teach the matching mage spell, but are never issued.
		if it.ID >= 2200062 && it.ID <= 2200064 {
			continue
		}
		if it.Kind == 5 && it.Job == job && it.Skill == 100*job+no {
			if id != 0 || it.ID <= 0 {
				return 0, false
			}
			id = it.ID
		}
	}
	return id, id != 0
}
