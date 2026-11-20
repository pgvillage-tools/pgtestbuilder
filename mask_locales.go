package main

// Built-in dictionaries for fake values for the locales DE and UK (NL is in
// mask_nl.go); locales/<CODE>.json can replace them (see locales.go). Common first names, surnames, street names and places of each
// country; combinations are random, so any resemblance to a real person or
// address is chance.

// localeAliases maps how a country is written in a country column to a locale
// (for locale_from); the keys are upper case.
var localeAliases = map[string][]string{
	"NL": {"NL", "NLD", "NETHERLANDS", "NEDERLAND", "THE NETHERLANDS", "HOLLAND", "PAYS-BAS", "NIEDERLANDE"},
	"DE": {"DE", "DEU", "GERMANY", "DUITSLAND", "DEUTSCHLAND", "ALLEMAGNE"},
	"UK": {"UK", "GB", "GBR", "UNITED KINGDOM", "GREAT BRITAIN", "ENGLAND", "SCOTLAND", "WALES", "NORTHERN IRELAND",
		"VERENIGD KONINKRIJK", "GROOT-BRITTANNIË", "ROYAUME-UNI", "VEREINIGTES KÖNIGREICH", "GROSSBRITANNIEN"},
}

var deFirstNames = []string{
	"Lukas", "Leon", "Finn", "Paul", "Jonas", "Elias", "Felix", "Max", "Noah", "Ben",
	"Thomas", "Michael", "Andreas", "Stefan", "Christian", "Markus", "Sebastian", "Daniel", "Tobias", "Florian",
	"Klaus", "Jürgen", "Wolfgang", "Uwe", "Frank", "Dieter", "Hans", "Peter", "Günter", "Bernd",
	"Mia", "Emma", "Hannah", "Sofia", "Lea", "Lina", "Marie", "Anna", "Lena", "Laura",
	"Julia", "Katharina", "Sarah", "Lisa", "Johanna", "Sabine", "Petra", "Monika", "Claudia", "Andrea",
	"Ursula", "Renate", "Birgit", "Susanne", "Heike", "Nicole", "Stefanie", "Anja", "Kerstin", "Melanie",
	"Mehmet", "Ali", "Ayşe", "Fatma", "Murat", "Elif", "Dimitri", "Natalia", "Piotr", "Agnieszka",
}

var deLastNames = []string{
	"Müller", "Schmidt", "Schneider", "Fischer", "Weber", "Meyer", "Wagner", "Becker", "Schulz", "Hoffmann",
	"Schäfer", "Koch", "Bauer", "Richter", "Klein", "Wolf", "Schröder", "Neumann", "Schwarz", "Zimmermann",
	"Braun", "Krüger", "Hofmann", "Hartmann", "Lange", "Schmitt", "Werner", "Schmitz", "Krause", "Meier",
	"Lehmann", "Schmid", "Schulze", "Maier", "Köhler", "Herrmann", "König", "Walter", "Mayer", "Huber",
	"Kaiser", "Fuchs", "Peters", "Lang", "Scholz", "Möller", "Weiß", "Jung", "Hahn", "Schubert",
	"Vogel", "Friedrich", "Keller", "Günther", "Frank", "Berger", "Winkler", "Roth", "Beck", "Lorenz",
	"Yılmaz", "Kaya", "Demir", "Şahin", "Nowak", "Kowalski", "Ivanov", "Popović", "Rossi", "Nguyen",
}

var deStreets = []string{
	"Hauptstraße", "Schulstraße", "Gartenstraße", "Bahnhofstraße", "Dorfstraße", "Bergstraße", "Kirchstraße", "Waldstraße", "Ringstraße", "Lindenstraße",
	"Schillerstraße", "Goethestraße", "Mozartstraße", "Wiesenweg", "Feldweg", "Birkenweg", "Ahornweg", "Am Markt", "Marktplatz", "Kirchplatz",
	"Friedrichstraße", "Wilhelmstraße", "Rosenstraße", "Talstraße", "Mühlenweg", "Lessingstraße", "Parkstraße", "Poststraße", "Blumenstraße", "Uferstraße",
	"Kastanienallee", "Lindenallee", "Schlossallee", "Bismarckstraße", "Beethovenstraße", "Industriestraße", "Am Bach", "Im Winkel", "Hafenstraße", "Sonnenweg",
}

var deCities = []string{
	"Berlin", "Hamburg", "München", "Köln", "Frankfurt am Main", "Stuttgart", "Düsseldorf", "Leipzig", "Dortmund", "Essen",
	"Bremen", "Dresden", "Hannover", "Nürnberg", "Duisburg", "Bochum", "Wuppertal", "Bielefeld", "Bonn", "Münster",
	"Mannheim", "Karlsruhe", "Augsburg", "Wiesbaden", "Mönchengladbach", "Gelsenkirchen", "Aachen", "Braunschweig", "Kiel", "Chemnitz",
	"Halle (Saale)", "Magdeburg", "Freiburg im Breisgau", "Krefeld", "Mainz", "Lübeck", "Erfurt", "Oberhausen", "Rostock", "Kassel",
}

var ukFirstNames = []string{
	"Oliver", "George", "Harry", "Noah", "Jack", "Leo", "Arthur", "Oscar", "Charlie", "Jacob",
	"James", "William", "Thomas", "Daniel", "Matthew", "Joshua", "Samuel", "Joseph", "David", "Andrew",
	"Paul", "Mark", "Richard", "Simon", "Stephen", "Robert", "John", "Michael", "Christopher", "Gareth",
	"Olivia", "Amelia", "Isla", "Ava", "Ivy", "Freya", "Lily", "Florence", "Mia", "Willow",
	"Emily", "Sophie", "Grace", "Chloe", "Jessica", "Hannah", "Charlotte", "Lucy", "Ellie", "Megan",
	"Sarah", "Emma", "Rebecca", "Laura", "Rachel", "Claire", "Helen", "Karen", "Susan", "Fiona",
	"Mohammed", "Muhammad", "Aisha", "Priya", "Arjun", "Ravi", "Amir", "Zara", "Kwame", "Chinedu",
}

var ukLastNames = []string{
	"Smith", "Jones", "Williams", "Taylor", "Brown", "Davies", "Evans", "Wilson", "Thomas", "Johnson",
	"Roberts", "Robinson", "Thompson", "Wright", "Walker", "White", "Edwards", "Hughes", "Green", "Hall",
	"Lewis", "Harris", "Clarke", "Patel", "Jackson", "Wood", "Turner", "Martin", "Cooper", "Hill",
	"Ward", "Morris", "Moore", "Clark", "Lee", "King", "Baker", "Harrison", "Morgan", "Allen",
	"James", "Scott", "Phillips", "Watson", "Davis", "Parker", "Price", "Bennett", "Young", "Griffiths",
	"Mitchell", "Kelly", "Cook", "Carter", "Richardson", "Bailey", "Collins", "Bell", "Shaw", "Murphy",
	"Khan", "Ali", "Hussain", "Ahmed", "Singh", "Kaur", "MacDonald", "Campbell", "Stewart", "O'Brien",
}

var ukStreets = []string{
	"High Street", "Station Road", "Main Street", "Park Road", "Church Road", "Church Street", "London Road", "Victoria Road", "Green Lane", "Manor Road",
	"Church Lane", "Park Avenue", "The Avenue", "The Crescent", "Queens Road", "New Road", "Grange Road", "Kings Road", "Kingsway", "Windsor Road",
	"Highfield Road", "Mill Lane", "Alexandra Road", "York Road", "Main Road", "Broadway", "King Street", "The Green", "Springfield Road", "George Street",
	"Victoria Street", "Albert Road", "Queensway", "New Street", "Stanley Road", "Mill Road", "Richmond Road", "Chester Road", "Elm Grove", "Oak Close",
}

var ukCities = []string{
	"London", "Birmingham", "Manchester", "Leeds", "Glasgow", "Sheffield", "Bradford", "Liverpool", "Edinburgh", "Bristol",
	"Cardiff", "Leicester", "Coventry", "Nottingham", "Newcastle upon Tyne", "Belfast", "Brighton", "Hull", "Plymouth", "Stoke-on-Trent",
	"Wolverhampton", "Derby", "Swansea", "Southampton", "Aberdeen", "Portsmouth", "York", "Peterborough", "Dundee", "Oxford",
	"Cambridge", "Norwich", "Exeter", "Bath", "Reading", "Milton Keynes", "Luton", "Ipswich", "Inverness", "Canterbury",
}

// ukPostcodeAreas are postcode areas used for fake UK postcodes.
var ukPostcodeAreas = []string{"B", "BS", "CF", "CB", "E", "EH", "G", "L", "LS", "M", "N", "NE", "NG", "NW", "OX", "S", "SE", "SW", "W", "YO"}

// Bank codes for fake IBANs: German BLZ (8 digits) and UK bank identifiers (4 letters).
var (
	deBankCodes = []string{"10010010", "20040000", "37040044", "50010517", "70020270", "12030000", "43060967", "60050101"}
	ukBankCodes = []string{"BARC", "LOYD", "HBUK", "NWBK", "MIDL", "NAIA", "SRLG", "MONZ"}
)

// ninoPrefixes are the allowed first two letters of a UK National Insurance number.
func ninoPrefixes() []string {
	var out []string
	for _, a := range "ABCEGHJKLMNOPRSTWXYZ" {
		for _, b := range "ABCEGHJKLMNPRSTWXYZ" {
			switch string(a) + string(b) {
			case "BG", "GB", "NK", "KN", "TN", "NT", "ZZ":
				continue
			}
			out = append(out, string(a)+string(b))
		}
	}
	return out
}

// Company names (fake_company): trade words and legal forms per locale.
var companyWords = map[string][]string{
	"NL": {"Techniek", "Bouw", "Transport", "Installatie", "Advies", "Handel", "Logistiek", "ICT", "Media", "Vastgoed", "Metaal", "Zorg"},
	"DE": {"Technik", "Bau", "Transport", "Logistik", "Beratung", "Handel", "Immobilien", "Metallbau", "Elektro", "Medien"},
	"UK": {"Engineering", "Building", "Transport", "Consulting", "Trading", "Logistics", "Property", "Electrical", "Media", "Services"},
}

var companyForms = map[string][]string{
	"NL": {"B.V.", "B.V.", "B.V.", "V.O.F."},
	"DE": {"GmbH", "GmbH", "AG", "KG", "GmbH & Co. KG"},
	"UK": {"Ltd", "Ltd", "Ltd", "plc", "LLP"},
}
