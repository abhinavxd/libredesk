import countries from '@countries'

export const countryCallingOptions = countries.map((country) => ({
    label: country.name,
    value: country.iso_2,
    emoji: country.emoji,
    calling_code: country.calling_code
}))

export const countryOptions = countries.map((country) => ({
    label: country.name,
    value: country.iso_2,
    emoji: country.emoji
}))

export const getCountryName = (code) => countries.find((country) => country.iso_2 === code)?.name || code || ''

export default countries
