package style

// propCache holds a style's computed values by property. A style that is
// parsed in full has some four hundred of them read, so a map grows through
// seven sizes and ends up ten kilobytes big; pages of an array are filled in
// place, and a style only asked for a few has only a few.
type propCache struct {
	pages []*propPage
}

type propPage struct {
	have uint32
	vals [32]string
}

func (c *propCache) get(p Prop) (string, bool) {
	i := int(p) >> 5
	if i >= len(c.pages) || c.pages[i] == nil {
		return "", false
	}
	pg := c.pages[i]
	if pg.have&(1<<(p&31)) == 0 {
		return "", false
	}
	return pg.vals[p&31], true
}

func (c *propCache) put(p Prop, v string) {
	if c.pages == nil {
		c.pages = make([]*propPage, NumProps>>5+1)
	}
	pg := c.pages[int(p)>>5]
	if pg == nil {
		pg = new(propPage)
		c.pages[int(p)>>5] = pg
	}
	pg.have |= 1 << (p & 31)
	pg.vals[p&31] = v
}
