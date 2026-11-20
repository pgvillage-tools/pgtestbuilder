package main

// Built-in dictionaries for fake values (locale NL). All values are common
// Dutch names and places; combinations are random.

var nlFirstNames = []string{
	"Jan", "Piet", "Kees", "Henk", "Johan", "Willem", "Gerrit", "Hans", "Peter", "Mark",
	"Dennis", "Bas", "Thijs", "Daan", "Sem", "Lucas", "Levi", "Finn", "Milan", "Jesse",
	"Ruben", "Tim", "Thomas", "Stijn", "Lars", "Bram", "Niels", "Jeroen", "Martijn", "Sander",
	"Erik", "Frank", "Rob", "Marco", "Koen", "Joost", "Wouter", "Arjen", "Gijs", "Teun",
	"Maria", "Anna", "Johanna", "Cornelia", "Elisabeth", "Wilhelmina", "Anja", "Ingrid", "Monique", "Sandra",
	"Linda", "Esther", "Petra", "Marieke", "Femke", "Sanne", "Lisa", "Eva", "Emma", "Julia",
	"Sophie", "Tess", "Zoë", "Mila", "Noor", "Lotte", "Fleur", "Iris", "Anouk", "Laura",
	"Kim", "Naomi", "Yara", "Lieke", "Romy", "Floor", "Ilse", "Merel", "Nina", "Saskia",
	"Mohamed", "Ahmed", "Youssef", "Fatima", "Aisha", "Priya", "Wei", "Ravi", "Selin", "Emre",
}

var nlLastNames = []string{
	"de Jong", "Jansen", "de Vries", "van den Berg", "van Dijk", "Bakker", "Janssen", "Visser", "Smit", "Meijer",
	"de Boer", "Mulder", "de Groot", "Bos", "Vos", "Peters", "Hendriks", "van Leeuwen", "Dekker", "Brouwer",
	"de Wit", "Dijkstra", "Smits", "de Graaf", "van der Meer", "van der Linden", "Kok", "Jacobs", "de Haan", "Vermeulen",
	"van den Heuvel", "van der Veen", "van den Broek", "de Bruijn", "de Bruin", "van der Heijden", "Schouten", "van Beek", "Willems", "van Vliet",
	"van de Ven", "Hoekstra", "Maas", "Verhoeven", "Koster", "van Dam", "van der Wal", "Prins", "Blom", "Huisman",
	"Peeters", "de Lange", "Kuijpers", "van Wijk", "Postma", "Kramer", "van den Bosch", "Kuiper", "Veenstra", "Bosch",
	"Timmermans", "Groen", "Gerritsen", "Boer", "van der Laan", "Scholten", "Koopman", "Wouters", "Martens", "Jonker",
	"Bouwman", "Evers", "Brink", "Haverkamp", "Wolters", "Hermans", "Molenaar", "Verbeek", "Schipper", "Bulut",
	"Yilmaz", "El Amrani", "Nguyen", "Kaya", "Lin", "Ramdin", "Sardjoe", "Tahiri", "Biharie", "Pinas",
}

var nlStreets = []string{
	"Kerkstraat", "Dorpsstraat", "Stationsweg", "Molenweg", "Schoolstraat", "Industrieweg", "Hoofdstraat", "Parallelweg", "Marktplein", "Havenkade",
	"Julianastraat", "Wilhelminastraat", "Beatrixlaan", "Nieuwstraat", "Raadhuisstraat", "Kastanjelaan", "Lindelaan", "Eikenlaan", "Beukenlaan", "Berkenlaan",
	"Prinses Irenestraat", "Oranjestraat", "Emmastraat", "Burgemeester de Withstraat", "Sportlaan", "Vondelstraat", "Rembrandtlaan", "Vermeerstraat", "Schubertlaan", "Mozartlaan",
	"Tulpstraat", "Rozenstraat", "Narcisstraat", "Zonnebloemstraat", "Akkerweg", "Veldweg", "Weteringkade", "Dijkweg", "Polderweg", "Slotlaan",
	"Brink", "Voorstraat", "Achterstraat", "Hoogstraat", "Langestraat", "Korte Kerkstraat", "Spoorlaan", "Kanaalweg", "Bosweg", "Heideweg",
}

var nlCities = []string{
	"Amsterdam", "Rotterdam", "Den Haag", "Utrecht", "Eindhoven", "Groningen", "Tilburg", "Almere", "Breda", "Nijmegen",
	"Apeldoorn", "Haarlem", "Arnhem", "Enschede", "Amersfoort", "Zaanstad", "Haarlemmermeer", "Den Bosch", "Zwolle", "Leiden",
	"Maastricht", "Dordrecht", "Zoetermeer", "Ede", "Leeuwarden", "Alphen aan den Rijn", "Emmen", "Westland", "Delft", "Venlo",
	"Deventer", "Helmond", "Oss", "Sittard", "Hilversum", "Amstelveen", "Heerlen", "Purmerend", "Roosendaal", "Schiedam",
	"Lelystad", "Alkmaar", "Hoorn", "Gouda", "Vlaardingen", "Assen", "Bergen op Zoom", "Capelle aan den IJssel", "Veenendaal", "Katwijk",
	"Zeist", "Nieuwegein", "Hardenberg", "Doetinchem", "Roermond", "Den Helder", "Hoogeveen", "Terneuzen", "Middelburg", "Harderwijk",
}

// nlBanks are bank codes used for fake IBANs.
var nlBanks = []string{"ABNA", "INGB", "RABO", "SNSB", "TRIO", "BUNQ", "ASNB", "KNAB"}
